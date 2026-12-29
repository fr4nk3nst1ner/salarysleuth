package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/http"
	"path/filepath"
	"regexp"
	"strings"
	"time"
)

// readyList is a job type the daily scan keeps ready besides the security
// list, so it opens at once instead of needing a live search.
type readyList struct {
	ID, Name   string
	Query      string // For LinkedIn and the company boards.
	BoardsAlso string // One more search for company boards only.
	Title      *regexp.Regexp
	Pages      int // Of LinkedIn results.
	Days       int // LinkedIn jobs posted in the last days; older ones stay a while.
}

var readyLists = []readyList{{
	ID: "software", Name: "Software engineering", Query: "Software Engineer", BoardsAlso: "Software Developer",
	Title: regexp.MustCompile(`(?i)\b(?:software|full[- ]?stack|front[- ]?end|back[- ]?end|web|mobile)\b.*\b(?:engineer|developer|development|architect|programmer)|\b(?:engineer|developer|architect|programmer).*\b(?:software|full[- ]?stack|front[- ]?end|back[- ]?end|web|mobile)\b`),
	Pages: 10, Days: 7,
}}

func (l readyList) file() string { return filepath.Join(config.DataDir, "lists", l.ID+".json") }

func (l readyList) read() (store JobStore, found bool, err error) {
	found, err = readStore(l.file(), "jobs", &store)
	return store, found, err
}

func (l readyList) save(store JobStore) error {
	data, err := json.Marshal(store)
	if err != nil {
		return err
	}
	return writeStore(l.file(), data)
}

// refreshReadyLists returns the problems it met. They never stop the scan of
// the main list, which runs first.
func refreshReadyLists(ctx context.Context, scan func(context.Context, string, int) []sourceOutcome) error {
	var problems []error
	for _, list := range readyLists {
		if err := list.refresh(ctx, scan); err != nil {
			problems = append(problems, fmt.Errorf("%s list: %w", list.Name, err))
		}
	}
	return errors.Join(problems...)
}

func (l readyList) refresh(ctx context.Context, scan func(context.Context, string, int) []sourceOutcome) error {
	outcomes := scan(withScope(ctx, scanScope{refresh: true, days: l.Days, boardsAlso: l.BoardsAlso}), l.Query, l.Pages)
	var observed []Job
	for i := range outcomes {
		observed = append(observed, outcomes[i].Jobs...)
		var kept []Job
		for _, job := range outcomes[i].Jobs {
			if l.Title.MatchString(job.Title) {
				kept = append(kept, job)
			}
		}
		outcomes[i].Jobs = kept
	}
	err := withJobsLocked(func() error {
		before, _, err := l.read()
		if err != nil {
			return err // Never replace a list that can't be read.
		}
		_, after := mergeSourceResults(before, outcomes)
		recordJobEvents(l.ID, observed, outcomes, before.Jobs, after.Jobs, time.Now())
		log.Printf("%s list: %d jobs. %s", l.Name, len(after.Jobs), sourceSummary(after))
		return l.save(after)
	})
	if err != nil {
		return err
	}
	return outcomeError(outcomes)
}

// saveReadyListPay adds pay read from job pages. Call it with the jobs locked.
func saveReadyListPay(read map[string]posting) error {
	var problems []error
	for _, list := range readyLists {
		store, found, err := list.read()
		if err == nil && found {
			changed := false
			for _, job := range store.Jobs {
				_, known := read[job.URL]
				changed = changed || (known && needsReading(job))
			}
			if changed {
				setPostedPay(store.Jobs, read)
				err = list.save(store)
			}
		}
		problems = append(problems, err)
	}
	return errors.Join(problems...)
}

// readyListProblems is what the operator is told. A source that fails for the
// main list is already reported there.
func readyListProblems(now time.Time) []string {
	var problems []string
	for _, list := range readyLists {
		store, found, err := list.read()
		if err != nil {
			problems = append(problems, "The "+strings.ToLower(list.Name)+" list can't be read, so it can't be updated.")
		} else if late := scanLateAfter(); found && late > 0 && !store.LastUpdated.IsZero() && now.Sub(store.LastUpdated) > late {
			problems = append(problems, "The "+strings.ToLower(list.Name)+" list was last updated "+store.LastUpdated.Format("Mon, Jan 2 at 3:04 PM")+".")
		}
	}
	return problems
}

// handleReadyList is open to everyone, like the main page.
func handleReadyList(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}
	if _, wait, _ := publicUsage.take(time.Now(), addressRules("list", clientAddress(r), 30, time.Minute)); wait > 0 {
		w.Header().Set("Retry-After", "60")
		jsonError(w, "Too many requests. Try again in a minute.", http.StatusTooManyRequests)
		return
	}
	for _, list := range readyLists {
		if r.URL.Path != "/api/lists/"+list.ID {
			continue
		}
		stored := storageSpan(r.Context(), "read ready list")
		store, found, err := list.read()
		stored()
		if err != nil {
			log.Printf("%s list: %v", list.Name, err)
			jsonError(w, "This list is unavailable right now", http.StatusServiceUnavailable)
			return
		}
		if !found || len(store.Jobs) == 0 {
			break
		}
		cfg, err := LoadConfig()
		if err != nil {
			cfg = getDefaultConfig()
		}
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(map[string]interface{}{
			"name": list.Name, "query": list.Query, "last_updated": store.LastUpdated, "jobs": dropRepeats(TagJobs(store.Jobs, cfg)),
		})
		return
	}
	jsonError(w, "No such list", http.StatusNotFound)
}
