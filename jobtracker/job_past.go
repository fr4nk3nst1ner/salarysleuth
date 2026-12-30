package main

import (
	"log"
	"path/filepath"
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
		open   map[string]bool
		closed jobEvent // The last listing, once none is open.
		past   jobPast
	}
	roles := make(map[string]*roleRecord)
	past := make(map[string]jobPast)
	changed := make(map[string]bool)
	words := func(text string) string {
		return strings.TrimSpace(notWords.ReplaceAllString(strings.ToLower(text), " "))
	}
	for _, event := range events {
		key := companySlug(event.Company) + "|" + words(event.Title) + "|" + words(event.Location)
		role := roles[key]
		if role == nil {
			role = &roleRecord{open: make(map[string]bool)}
			roles[key] = role
		}
		switch event.Event {
		case jobOpen, jobOpened:
			if role.open[event.ID] {
				continue // In another list, or at the start of a month.
			}
			if last := role.closed; event.Event == jobOpened && len(role.open) == 0 && last.ID != "" && last.ID != event.ID {
				// A new address or a new list isn't a new posting: its date must be newer.
				if again := event.Posted != "" && last.Posted != "" && event.Posted > last.Posted; again && event.Time.Sub(last.Time) <= postedAgainWithin {
					role.past.Again++
					if role.past.Since == "" {
						role.past.Since = last.Posted
					}
				} else if event.Time.Sub(last.Time) > postedAgainWithin {
					role.past = jobPast{}
				}
			}
			role.open[event.ID] = true
			if role.past.Again > 0 {
				job := past[event.ID]
				job.Again, job.Since = role.past.Again, role.past.Since
				past[event.ID] = job
			}
		case jobClosed:
			if role.open[event.ID] {
				delete(role.open, event.ID)
				role.closed = event
			}
		case jobPayChanged:
			change := event.ID + "\n" + event.PayBefore + "\n" + event.Pay + "\n" + event.Time.Format(time.DateOnly)
			if changed[change] || otherCurrency.FindString(event.PayBefore) != otherCurrency.FindString(event.Pay) {
				continue
			}
			changed[change] = true
			lowBefore, highBefore := yearlyPay(event.PayBefore)
			low, high := yearlyPay(event.Pay)
			job := past[event.ID]
			switch {
			case highBefore == 0 || high == 0 || low == lowBefore && high == highBefore:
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
