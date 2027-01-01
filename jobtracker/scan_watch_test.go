package main

import (
	"errors"
	"strings"
	"testing"
	"time"
)

func TestScanWatchTellsOnceAndAgainWhenFixed(t *testing.T) {
	storageFixture(t)
	now := time.Now()
	set := func(health SourceHealth) {
		t.Helper()
		if err := saveJobStore(JobStore{Jobs: []Job{}, Sources: map[string]SourceHealth{"linkedin": health}}); err != nil {
			t.Fatal(err)
		}
	}
	var sent []string
	var fail error
	watch := func(at time.Time) string {
		sent = nil
		for range 2 { // The second look must stay quiet once a message arrived.
			watchScans(at, func(text string) error { sent = append(sent, text); return fail })
		}
		if fail == nil && len(sent) > 1 {
			t.Errorf("told twice: %q", sent)
		}
		return strings.Join(sent, "|")
	}
	good := SourceHealth{Status: "success", LastAttempt: now, LastSuccess: now, Found: 100, Usual: 100}
	set(good)
	if got := watch(now); got != "" {
		t.Error(got)
	}
	if got := watch(now.Add(25 * time.Hour)); got != "" {
		t.Error(got)
	}
	if got := watch(now.Add(27 * time.Hour)); !strings.Contains(got, "No scan has finished since") {
		t.Error(got)
	}
	if got := watch(now); !strings.Contains(got, "working again") {
		t.Error(got)
	}
	t.Setenv("SCAN_LATE_HOURS", "170")
	if got := watch(now.Add(27 * time.Hour)); got != "" {
		t.Error(got)
	}
	for want, change := range map[string]func(*SourceHealth){
		"LinkedIn could not be read":               func(h *SourceHealth) { h.Status = "failed" },
		"only partly read":                         func(h *SourceHealth) { h.Status, h.LastSuccess = "partial", now.Add(-72*time.Hour) },
		"LinkedIn returned less than a quarter of": func(h *SourceHealth) { h.Found = 24 },
		"no longer has a job board for Acme":       func(h *SourceHealth) { h.Warnings = []sourceWarning{{Code: "board_not_found", Company: "Acme"}} },
	} {
		health := good
		change(&health)
		set(health)
		fail = errors.New("offline")
		watch(now)
		if len(sent) != 2 {
			t.Errorf("%s: a failed message must be tried again", want)
		}
		fail = nil
		if got := watch(now); !strings.Contains(got, want) {
			t.Errorf("want %q, got %q", want, got)
		}
		set(good)
		watch(now)
	}
	for _, quiet := range []SourceHealth{
		{Status: "partial", LastAttempt: now, LastSuccess: now.Add(-24 * time.Hour), Found: 90, Usual: 100},
		{Status: "success", LastAttempt: now, LastSuccess: now, Found: 25, Usual: 100}, // A light day in turn.
		{Status: "success", LastAttempt: now, LastSuccess: now, Found: 3, Usual: 10},
		{Status: "success", LastAttempt: now, LastSuccess: now, Found: 90, Usual: 100, Warnings: []sourceWarning{{Code: "board_removed", Company: "Old"}}},
	} {
		set(quiet)
		if got := watch(now); got != "" {
			t.Error(got)
		}
	}
}

func TestBoardsAreExpectedToFindHalf(t *testing.T) {
	now := time.Now()
	for found, want := range map[int]int{49: 1, 50: 0} {
		got := scanProblems(JobStore{Sources: map[string]SourceHealth{"lever": {Status: "success", LastAttempt: now, LastSuccess: now, Found: found, Usual: 100}}}, now)
		if len(got) != want || want == 1 && !strings.Contains(got[0], "Lever returned less than half") {
			t.Error(found, got)
		}
	}
}

func TestLastingDropBecomesNormal(t *testing.T) {
	store := JobStore{Sources: map[string]SourceHealth{"lever": {Found: 100, Usual: 100}}}
	jobs := make([]Job, 40)
	low := 0
	for scan := 0; scan < 10; scan++ {
		_, store = mergeSourceResults(store, []sourceOutcome{{Source: "lever", Status: "success", Final: true, Jobs: jobs}})
		if len(scanProblems(store, time.Now())) > 0 {
			low++
		}
	}
	if low < 1 || low > 5 {
		t.Errorf("reported for %d scans", low)
	}
}
