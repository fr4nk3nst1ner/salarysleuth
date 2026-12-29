package main

import (
	"encoding/json"
	"log"
	"math"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"
)

// Pay history keeps one small summary of typical pay a day, because pay in
// closed ads can't be looked up later.

const (
	minPayRoles     = 5 // As on the page: fewer describe one employer.
	minPayCompanies = 3
)

type paySummary struct {
	Low       int `json:"low"` // Medians, in dollars a year.
	High      int `json:"high"`
	Roles     int `json:"roles"`
	Employers int `json:"employers"`
}

type payDay struct {
	Date string                `json:"date"`
	Pay  map[string]paySummary `json:"pay"` // "all", "level:senior", "state:TX", "category:appsec level:senior", ...
	// The same for each ready-made list, without the security specialties.
	Lists map[string]map[string]paySummary `json:"lists,omitempty"`
}

type payHistory struct {
	Days []payDay `json:"days"`
}

func payHistoryFile() string { return filepath.Join(config.DataDir, "pay_history.json") }

var otherCurrency = regexp.MustCompile(`[£€]|\b(?:CA|C|AU|A)\$|\b(?:CAD|AUD|EUR|GBP|CHF|SGD)\b`)

// dollarPay and payRows follow the page's typical pay (page/pay.js);
// TestPayAgreesWithThePage compares them.
func dollarPay(job TaggedJob) bool {
	return !job.Job.International && job.Tags.PayLow > 0 && job.Tags.PayHigh > 0 && !otherCurrency.MatchString(job.Job.SalaryRange)
}

func payRows(jobs []TaggedJob, keysOf func(TaggedJob) []string) map[string]paySummary {
	type numbers struct {
		low, high []float64
		employers map[string]bool
	}
	words := func(text string) string {
		return strings.TrimSpace(notWords.ReplaceAllString(strings.ToLower(text), " "))
	}
	rows := make(map[string]*numbers)
	counted := make(map[string]bool)
	for _, job := range jobs {
		if !dollarPay(job) {
			continue
		}
		role := words(job.Job.Company) + "|" + words(job.Job.Title)
		if role == "|" {
			role = "id|" + job.Job.ID
		}
		for _, key := range keysOf(job) {
			if counted[role+"\n"+key] { // Once per role, however many places list it.
				continue
			}
			counted[role+"\n"+key] = true
			row := rows[key]
			if row == nil {
				row = &numbers{employers: make(map[string]bool)}
				rows[key] = row
			}
			row.low, row.high = append(row.low, job.Tags.PayLow), append(row.high, job.Tags.PayHigh)
			row.employers[strings.ToLower(strings.TrimSpace(job.Job.Company))] = true
		}
	}
	summaries := make(map[string]paySummary, len(rows))
	for key, row := range rows {
		summaries[key] = paySummary{Low: median(row.low), High: median(row.high), Roles: len(row.low), Employers: len(row.employers)}
	}
	return summaries
}

func median(numbers []float64) int {
	sort.Float64s(numbers)
	middle := len(numbers) / 2
	if len(numbers)%2 == 1 {
		return int(math.Round(numbers[middle]))
	}
	return int(math.Round((numbers[middle-1] + numbers[middle]) / 2))
}

func payToday(jobs []TaggedJob) map[string]paySummary {
	rows := payRows(jobs, func(job TaggedJob) []string {
		keys := []string{"all"}
		level := ""
		if job.Tags.Level != "" {
			level = "level:" + job.Tags.Level
			keys = append(keys, level)
		}
		for _, state := range job.Tags.States {
			keys = append(keys, "state:"+state)
		}
		for _, category := range job.Tags.Categories {
			keys = append(keys, "category:"+category)
			if level != "" {
				keys = append(keys, "category:"+category+" "+level)
			}
		}
		return keys
	})
	for key, row := range rows {
		if row.Roles < minPayRoles || row.Employers < minPayCompanies {
			delete(rows, key)
		}
	}
	return rows
}

// startPayHistory looks every hour, because the pay on LinkedIn's pages is read
// for hours after a scan. The day's last look is the one that stays.
func startPayHistory() {
	go func() {
		for {
			if err := recordPay(time.Now()); err != nil {
				log.Printf("Pay history not saved: %v", err)
			}
			time.Sleep(time.Hour)
		}
	}()
}

func recordPay(now time.Time) error {
	store, err := readJobStore()
	if err != nil {
		return err
	}
	date := now.Format(time.DateOnly)
	if store.LastUpdated.In(now.Location()).Format(time.DateOnly) != date {
		return nil // No scan yet today; yesterday's jobs aren't today's pay.
	}
	cfg, err := LoadConfig()
	if err != nil {
		cfg = getDefaultConfig()
	}
	var shown []TaggedJob
	for _, job := range dropRepeats(TagJobs(store.Jobs, cfg)) {
		if !job.Tags.IsExcluded {
			shown = append(shown, job)
		}
	}
	today := payDay{Date: date, Pay: payToday(shown)}
	for _, list := range readyLists {
		ready, _, err := list.read()
		if err != nil || ready.LastUpdated.In(now.Location()).Format(time.DateOnly) != date {
			continue
		}
		pay := payToday(dropRepeats(TagJobs(ready.Jobs, cfg)))
		for key := range pay {
			if strings.HasPrefix(key, "category:") {
				delete(pay, key)
			}
		}
		if today.Lists == nil {
			today.Lists = make(map[string]map[string]paySummary)
		}
		today.Lists[list.ID] = pay
	}
	if len(today.Pay) == 0 {
		return nil
	}
	var history payHistory
	if _, err := readStore(payHistoryFile(), "days", &history); err != nil {
		return err // Never replace a history that can't be read.
	}
	if last := len(history.Days) - 1; last >= 0 && history.Days[last].Date == date {
		history.Days[last] = today
	} else {
		history.Days = append(history.Days, today)
	}
	data, err := json.Marshal(history)
	if err != nil {
		return err
	}
	return writeStore(payHistoryFile(), data)
}
