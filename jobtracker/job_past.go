package main

import (
	"log"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"
)

// jobPast is what earlier scans say about an open job. It states what happened,
// never why.
type jobPast struct {
	Again   int    `json:"again,omitempty"`   // Times the company closed the role and posted it anew.
	Since   string `json:"since,omitempty"`   // When it was first posted, if it was posted again.
	Raised  int    `json:"raised,omitempty"`  // Times its posted pay went up.
	Lowered int    `json:"lowered,omitempty"` // Times it went down.
	PayWas  string `json:"pay_was,omitempty"` // Before the last of those changes.
}

const (
	postedAgainWithin = 60 * 24 * time.Hour
	pastMonths        = 13
)

// recordedPast reads the job history. Only company boards tell when a job
// closed; LinkedIn hides open jobs too.
func recordedPast() (map[string]jobPast, error) {
	names, err := filepath.Glob(filepath.Join(jobEventsFolder(), "*.jsonl")) // Sorted.
	if err != nil {
		return nil, err
	}
	var events []jobEvent
	for _, name := range names[max(0, len(names)-pastMonths):] {
		data, err := readJobEvents(name)
		if err != nil {
			return nil, err
		}
		month, damaged := decodeJobEvents(data)
		if damaged > 0 {
			log.Printf("Job history: skipped %d lines that can't be read in %s", damaged, filepath.Base(name))
		}
		for _, event := range month {
			if slices.Contains(boardSources, event.Source) && event.Event != jobsScanned {
				events = append(events, event)
			}
		}
	}
	return pastOf(events), nil
}

func pastOf(events []jobEvent) map[string]jobPast {
	// A scan writes what opened before what closed, and lists are scanned minutes apart.
	order := func(event jobEvent) int {
		if event.Event == jobClosed {
			return 0
		}
		return 1
	}
	slices.SortStableFunc(events, func(a, b jobEvent) int {
		if days := strings.Compare(a.Time.Format(time.DateOnly), b.Time.Format(time.DateOnly)); days != 0 {
			return days
		}
		return order(a) - order(b)
	})
	type roleRecord struct {
		open   map[string]jobPast // Each open listing, with how often it was posted again.
		closed jobEvent           // The last listing, once none is open.
		past   jobPast            // Of that listing.
	}
	roles := make(map[string]*roleRecord)
	past := make(map[string]jobPast)
	pay := make(map[string]string) // Now, by job, however many lists report it.
	words := func(text string) string {
		return strings.TrimSpace(notWords.ReplaceAllString(strings.ToLower(text), " "))
	}
	for _, event := range events {
		key := companySlug(event.Company) + "|" + words(event.Title) + "|" + words(event.Location)
		role := roles[key]
		if role == nil {
			role = &roleRecord{open: make(map[string]jobPast)}
			roles[key] = role
		}
		switch event.Event {
		case jobOpen, jobOpened:
			if pay[event.ID] == "" {
				pay[event.ID] = event.Pay
			}
			if _, open := role.open[event.ID]; open {
				continue // In another list, or at the start of a month.
			}
			var now jobPast
			last := role.closed
			if event.Event == jobOpened && len(role.open) == 0 && last.ID != "" && last.ID != event.ID && last.Source == event.Source &&
				event.Time.Sub(last.Time) <= postedAgainWithin && last.Posted != "" && event.Posted >= lastDay(last) {
				now = jobPast{Again: role.past.Again + 1, Since: role.past.Since}
				if now.Since == "" {
					now.Since = last.Posted
				}
				job := past[event.ID]
				job.Again, job.Since = now.Again, now.Since
				past[event.ID] = job
			}
			role.open[event.ID] = now
		case jobClosed:
			if was, open := role.open[event.ID]; open {
				delete(role.open, event.ID)
				role.closed, role.past = event, was
			}
		case jobPayChanged:
			// Lists are scanned at different times, so each can report the same change.
			if known := pay[event.ID]; known != "" && !samePay(known, event.PayBefore) {
				continue
			}
			pay[event.ID] = event.Pay
			lowBefore, highBefore := yearlyPay(event.PayBefore)
			low, high := yearlyPay(event.Pay)
			if highBefore == 0 || high == 0 || payPeriod(event.PayBefore) != payPeriod(event.Pay) ||
				otherCurrency.FindString(event.PayBefore) != otherCurrency.FindString(event.Pay) {
				continue // An hourly rate only becomes yearly pay by a guess.
			}
			job := past[event.ID]
			switch {
			case low == lowBefore && high == highBefore:
				continue
			case low >= lowBefore && high >= highBefore:
				job.Raised++
			case low <= lowBefore && high <= highBefore:
				job.Lowered++
			default:
				continue // Wider or narrower, which is neither.
			}
			job.PayWas = event.PayBefore
			past[event.ID] = job
		}
	}
	return past
}

// lastDay is when a closed listing was last there. A newer one posted before
// that isn't the same role coming back.
func lastDay(closed jobEvent) string {
	if closed.LastSeen != "" {
		return closed.LastSeen
	}
	return closed.Time.UTC().Format(time.DateOnly)
}

var hourlyPay = regexp.MustCompile(`(?i)\bhour|\bhr\b`)

// payPeriod tells hourly from yearly pay and so on. A small plain number is an
// hourly rate even if the ad doesn't say so.
func payPeriod(text string) int {
	if low, high := yearlyPay(text); hourlyPay.MatchString(text) || high > 0 && low < 1000 {
		return 0
	}
	for i, period := range payPeriods {
		if period.pattern.MatchString(text) {
			return i
		}
	}
	return -1
}

// addPageFacts gives the page what is known beyond the scan itself: each
// company's own page, and the job's past.
func addPageFacts(jobs []TaggedJob) []TaggedJob {
	site := publicPages.Load()
	if site == nil {
		return jobs
	}
	for i := range jobs {
		if !slices.Contains(boardSources, jobs[i].Job.Source) {
			continue
		}
		jobs[i].Tags.CompanyPage = site.companies[jobs[i].Job.Company]
		if past, found := site.past[jobs[i].Job.ID]; found {
			jobs[i].Tags.Past = &past
		}
	}
	return jobs
}
