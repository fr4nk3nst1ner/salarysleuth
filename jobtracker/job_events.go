package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"io/fs"
	"log"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"
)

// jobEvent is one line of the record of what scans saw. Jobs leave the lists
// when they close, so this is the only place their past is kept.
type jobEvent struct {
	Time  time.Time `json:"time"`
	List  string    `json:"list"`  // "main", or the ID of a ready-made list. A job can be in several.
	Event string    `json:"event"` // One of those below.

	ID            string `json:"id,omitempty"`
	Company       string `json:"company,omitempty"`
	Title         string `json:"title,omitempty"`
	Location      string `json:"location,omitempty"`
	Source        string `json:"source,omitempty"`
	Pay           string `json:"pay,omitempty"`
	PayBefore     string `json:"pay_before,omitempty"` // Empty when pay is new rather than changed.
	Posted        string `json:"posted,omitempty"`
	LastSeen      string `json:"last_seen,omitempty"`
	International bool   `json:"international,omitempty"`

	Sources []string `json:"sources,omitempty"` // Those a scan read completely.
	Known   []string `json:"known,omitempty"`   // Those read before this month.
}

const (
	mainList = "main"

	jobsScanned   = "scan"    // Once for every scan.
	jobOpened     = "opened"  // Its posting date tells whether it is new, or only new to the list.
	jobClosed     = "closed"  // Its company board no longer has it.
	jobUnseen     = "unseen"  // LinkedIn stopped showing it, which it also does with open jobs.
	jobDropped    = "dropped" // Still posted, but it no longer fits the list.
	jobPayChanged = "pay"
	// The jobs found by the first scan of a source, and those open when a month
	// starts, so that each month's file can be read alone.
	jobOpen = "open"
)

func jobEventsFolder() string { return filepath.Join(config.DataDir, "job_events") }

func jobEventsFile(now time.Time) string {
	return filepath.Join(jobEventsFolder(), now.UTC().Format("2006-01")+".jsonl")
}

// recordJobEvents adds what is different from the record itself, not from the
// last scan, so changes that could not be saved are caught by the next one.
// observed is what the sources sent before the list's own rules; before and
// after are the saved jobs. Call it with the jobs locked. A scan never fails
// because of it.
func recordJobEvents(list string, observed []Job, outcomes []sourceOutcome, before, after []Job, now time.Time) {
	if err := addJobEvents(list, observed, outcomes, before, after, now); err != nil {
		log.Printf("Job history not saved (%s), trying again after the next scan: %v", list, err)
	}
}

func addJobEvents(list string, observed []Job, outcomes []sourceOutcome, before, after []Job, now time.Time) error {
	file := jobEventsFile(now)
	saved, err := readJobEvents(file)
	if err != nil {
		return err
	}
	open, known, started := openInRecord(list, saved)
	if !started {
		if open, known, err = openBefore(list, file); err != nil {
			return err
		}
	}

	var lines bytes.Buffer
	add := func(event jobEvent) {
		event.Time, event.List = now.UTC().Truncate(time.Second), list
		data, _ := json.Marshal(event)
		lines.Write(append(data, '\n'))
	}
	scan := jobEvent{Event: jobsScanned}
	read := make(map[string]bool) // Sources whose missing jobs are really missing.
	for _, o := range outcomes {
		complete := o.Final && o.Status == "success"
		if complete {
			scan.Sources = append(scan.Sources, o.Source)
		}
		read[o.Source] = complete || (o.Source == "linkedin" && len(o.Jobs) > 0)
	}
	if !started {
		scan.Known = slices.Sorted(maps.Keys(known))
	}
	add(scan)

	// A job's ID holds its title, which can change; its link stays.
	posted := make(map[string]bool)
	for _, job := range observed {
		posted[job.ID], posted[postingLink(job)] = true, true
	}
	seen := func(job Job) bool {
		link := postingLink(job)
		return posted[job.ID] || (link != "" && posted[link])
	}
	stored := make(map[string]Job, len(before))
	for _, job := range before {
		stored[job.ID] = job
	}
	current, copies := make(map[string]Job, len(after)), make(map[string]int)
	var order []string
	for _, job := range after {
		if job.ID == "" {
			continue // From a very old version.
		}
		if copies[job.ID]++; copies[job.ID] == 1 {
			current[job.ID] = job
			order = append(order, job.ID)
		}
	}
	for _, id := range order {
		job := current[id]
		event := jobEvent{ID: id, Company: job.Company, Title: job.Title, Location: job.Location, Source: job.Source, Pay: plainPay(job.SalaryRange), Posted: job.Posted, International: job.International}
		was, found := open[id]
		switch {
		case !found && known[job.Source]:
			if !seen(job) {
				continue // Only kept, such as after a restore. It may be long closed.
			}
			event.Event = jobOpened
		case !found:
			event.Event = jobOpen
		case event.Pay != "" && copies[id] == 1 && !samePay(was.Pay, event.Pay):
			event.Event, event.PayBefore = jobPayChanged, was.Pay
		default:
			if !started && was.Pay != "" {
				event.Pay = was.Pay // As the record has it, for the month's first lines.
			}
		}
		if event.Event != "" {
			add(event)
		}
		if !started && event.Event != jobOpen {
			event.Event, event.PayBefore = jobOpen, ""
			add(event)
		}
	}
	for id, was := range open {
		if _, found := current[id]; found {
			continue
		}
		job, saved := stored[id]
		if !saved {
			job = Job{ID: id}
		}
		gone := jobEvent{Event: jobClosed, ID: id, Company: was.Company, Title: was.Title, Location: was.Location, Source: was.Source, Pay: was.Pay, Posted: was.Posted, International: was.International}
		if saved && !job.LastSeen.IsZero() {
			gone.LastSeen = job.LastSeen.UTC().Format(time.DateOnly)
		}
		unknown := !read[was.Source]
		switch {
		case seen(job):
			gone.Event = jobDropped
		case was.Source == "linkedin":
			gone.Event = jobUnseen
			// One missing from the saved jobs may have been seen a moment ago.
			unknown = unknown || (!saved && now.Sub(was.Time) < keepUnseenLinkedIn)
		}
		if unknown {
			if !started {
				was.Event = jobOpen // Not known to be gone.
				add(was)
			}
			continue
		}
		add(gone)
	}
	if len(saved) > 0 && saved[len(saved)-1] != '\n' {
		saved = append(saved, '\n')
	}
	return writeStore(file, append(saved, lines.Bytes()...))
}

func readJobEvents(file string) ([]byte, error) {
	data, err := os.ReadFile(file)
	if errors.Is(err, fs.ErrNotExist) && !brokenLink(file) {
		return nil, nil
	}
	return data, err
}

// decodeJobEvents skips lines it can't read. They stay in the file.
func decodeJobEvents(data []byte) (events []jobEvent, damaged int) {
	for line := range bytes.Lines(data) {
		var event jobEvent
		if len(bytes.TrimSpace(line)) == 0 {
			continue
		}
		if json.Unmarshal(line, &event) != nil || event.Event == "" || (event.ID == "" && event.Event != jobsScanned) {
			damaged++
			continue
		}
		events = append(events, event)
	}
	return events, damaged
}

// openInRecord replays a file: the jobs a list had open at its end, the sources
// read so far, and whether the file has anything about that list.
func openInRecord(list string, data []byte) (open map[string]jobEvent, known map[string]bool, started bool) {
	open, known = make(map[string]jobEvent), make(map[string]bool)
	events, damaged := decodeJobEvents(data)
	if damaged > 0 {
		log.Printf("Job history: skipped %d lines that can't be read", damaged)
	}
	for _, event := range events {
		if event.List != list {
			continue
		}
		started = true
		switch event.Event {
		case jobClosed, jobUnseen, jobDropped:
			delete(open, event.ID)
		case jobsScanned:
			for _, source := range append(event.Sources, event.Known...) {
				known[source] = true
			}
		default:
			open[event.ID], known[event.Source] = event, true
		}
	}
	return open, known, started
}

// openBefore looks for a list in the newest file older than this one.
func openBefore(list, file string) (map[string]jobEvent, map[string]bool, error) {
	names, err := filepath.Glob(filepath.Join(jobEventsFolder(), "*.jsonl")) // Sorted.
	if err != nil {
		return nil, nil, err
	}
	for i := len(names) - 1; i >= 0; i-- {
		if names[i] >= file {
			continue
		}
		data, err := readJobEvents(names[i])
		if err != nil {
			return nil, nil, err
		}
		if open, known, started := openInRecord(list, data); started {
			return open, known, nil
		}
	}
	return nil, nil, nil
}

func plainPay(pay string) string {
	if pay == noPay {
		return ""
	}
	return strings.Join(strings.Fields(pay), " ")
}

// samePay tells a change of pay from a change in how it is written.
func samePay(a, b string) bool {
	if a == b {
		return true
	}
	lowA, highA := yearlyPay(a)
	lowB, highB := yearlyPay(b)
	return highA > 0 && lowA == lowB && highA == highB && otherCurrency.FindString(a) == otherCurrency.FindString(b)
}

var processStart = time.Now()

// jobHistoryProblems is what the operator is told when scans are saved but
// their record isn't.
func jobHistoryProblems(store JobStore) []string {
	names, _ := filepath.Glob(filepath.Join(jobEventsFolder(), "*.jsonl"))
	if len(names) == 0 && store.LastUpdated.Before(processStart) {
		return nil // Perhaps no scan since the record was added.
	}
	var last time.Time
	var err error
	// The month can turn between two lists of one scan.
	for _, name := range names[max(0, len(names)-2):] {
		data, readErr := readJobEvents(name)
		err = errors.Join(err, readErr)
		events, _ := decodeJobEvents(data)
		for _, event := range events {
			if event.List == mainList && event.Event == jobsScanned {
				last = event.Time
			}
		}
	}
	if err != nil || last.Before(store.LastUpdated.Add(-time.Minute)) {
		return []string{"The history of opened and closed jobs isn't being saved."}
	}
	return nil
}

// keepJobEvents carries the record over a restore: it can't be made again, and
// the copy in a backup is only an earlier part of it.
func keepJobEvents(root, staging string) error {
	names, err := filepath.Glob(filepath.Join(root, "job_events", "*.jsonl"))
	if err != nil {
		return err
	}
	if _, err := os.Lstat(filepath.Join(root, restoreMarker)); err == nil {
		// An interrupted restore may have moved it already.
		moved, err := filepath.Glob(filepath.Join(root, replacedPrefix+"*", "job_events", "*.jsonl"))
		if err != nil {
			return err
		}
		names = append(names, moved...)
	}
	for _, name := range names {
		live, err := os.ReadFile(name)
		if err != nil {
			return err
		}
		target := filepath.Join(staging, "job_events", filepath.Base(name))
		if restored, err := os.ReadFile(target); err == nil && len(restored) >= len(live) {
			continue
		}
		if err := writeStore(target, live); err != nil {
			return err
		}
	}
	return nil
}
