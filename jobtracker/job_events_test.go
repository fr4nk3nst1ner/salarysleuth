package main

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"
	"time"
)

// eventsAfter lists the events added since the record had this many.
func eventsAfter(t *testing.T, now time.Time, skip int) (string, int) {
	t.Helper()
	data, err := os.ReadFile(jobEventsFile(now))
	if err != nil && !os.IsNotExist(err) {
		t.Fatal(err)
	}
	events, _ := decodeJobEvents(data)
	var short []string
	for _, e := range events[skip:] {
		if e.Event != jobsScanned {
			short = append(short, strings.TrimSuffix(fmt.Sprintf("%s:%s:%s:%s>%s", e.List, e.Event, e.ID, e.PayBefore, e.Pay), ":>"))
		}
	}
	sort.Strings(short)
	return strings.Join(short, " "), len(events)
}

func TestScansRecordWhatChanged(t *testing.T) {
	publicFixture(t)
	fakePay(t, func([]string, func(string, posting)) error { return nil })
	now, count := time.Now(), 0
	scan := func(want string, outcomes ...sourceOutcome) {
		t.Helper()
		for _, o := range outcomes {
			for i := range o.Jobs {
				o.Jobs[i].URL, o.Jobs[i].Source = "https://x.test/"+o.Jobs[i].ID, o.Source
				if o.Jobs[i].Title == "" {
					o.Jobs[i].Title = "Security Engineer"
				}
			}
		}
		refreshWith(context.Background(), func(context.Context, string, int) []sourceOutcome { return outcomes }, 1, 0)
		var got string
		if got, count = eventsAfter(t, now, count); got != want {
			t.Errorf("got  %s\nwant %s", got, want)
		}
	}
	from := func(source, status string, jobs ...Job) sourceOutcome {
		return sourceOutcome{Source: source, Status: status, Final: true, Jobs: jobs}
	}
	scan("main:open:a:>$100,000 main:open:b", from("lever", "success", Job{ID: "a", SalaryRange: "$100,000"}, Job{ID: "b"}))
	scan("", from("lever", "success", Job{ID: "a", SalaryRange: "$100,000.00"}, Job{ID: "b"}))
	scan("", from("lever", "failed"))
	scan("", from("lever", "partial", Job{ID: "a"}))
	scan("main:pay:a:$100,000>$120,000 main:pay:b:>$90,000", from("lever", "success", Job{ID: "a", SalaryRange: "$120,000"}, Job{ID: "b", SalaryRange: "$90,000"}))
	scan("main:closed:b:>$90,000 main:opened:c", from("lever", "success", Job{ID: "a"}, Job{ID: "c"}))
	// A source's first jobs aren't news, and neither is one that stops fitting the list.
	scan("main:dropped:c main:open:g", from("lever", "success", Job{ID: "a"}, Job{ID: "c", Title: "Baker"}), from("greenhouse", "success", Job{ID: "g"}))

	// Whatever could not be saved is caught by the next scan, once.
	folder := jobEventsFolder()
	os.Rename(folder, folder+"-away")
	os.WriteFile(folder, nil, 0600)
	refreshWith(context.Background(), func(context.Context, string, int) []sourceOutcome {
		return []sourceOutcome{from("lever", "success", Job{ID: "d", URL: "https://x.test/d", Title: "Security Engineer", Source: "lever"})}
	}, 1, 0)
	os.Remove(folder)
	os.Rename(folder+"-away", folder)
	store, _ := readJobStore()
	if problems := jobHistoryProblems(JobStore{LastUpdated: store.LastUpdated.Add(time.Hour)}); len(problems) != 1 {
		t.Error("nobody is told that the record stopped")
	}
	scan("main:closed:a:>$120,000 main:opened:d", from("lever", "success", Job{ID: "d"}))
	if problems := jobHistoryProblems(loadJobStore()); len(problems) != 0 {
		t.Error(problems)
	}

	// Losing the list doesn't close its jobs, and a damaged line stops nothing.
	os.Remove(filepath.Join(config.DataDir, "jobs.json"))
	scan("", from("lever", "partial"))
	data, _ := os.ReadFile(jobEventsFile(now))
	os.WriteFile(jobEventsFile(now), append(data, "{broken"...), 0600)
	scan("main:opened:e", from("lever", "success", Job{ID: "d"}, Job{ID: "e"}))
	if data, _ = os.ReadFile(jobEventsFile(now)); !strings.Contains(string(data), "{broken\n") {
		t.Error("the damaged line was removed")
	}
}

func TestRecordOfLinkedInAndRepeatedJobs(t *testing.T) {
	publicFixture(t)
	now := time.Now()
	linkedIn := []sourceOutcome{{Source: "linkedin", Status: "partial", Final: true, Jobs: []Job{{ID: "x"}}}}
	var saved []Job
	record := func(after ...Job) {
		for i := range after {
			after[i].Source = "linkedin"
		}
		recordJobEvents(mainList, nil, linkedIn, saved, after, now)
		saved = after
	}
	record(Job{ID: "a"}, Job{ID: "x", SalaryRange: "$1"}, Job{ID: "x", SalaryRange: "$2"}, Job{Title: "no ID"})
	record(Job{ID: "x", SalaryRange: "$2"}, Job{ID: "x", SalaryRange: "$1"})
	if got, _ := eventsAfter(t, now, 0); got != "main:open:a main:open:x:>$1 main:unseen:a" {
		t.Error(got)
	}
}

func TestEachMonthStartsWithTheOpenJobs(t *testing.T) {
	publicFixture(t)
	outcomes := []sourceOutcome{{Source: "lever", Status: "success", Final: true}}
	a, b, c := Job{ID: "a", Source: "lever"}, Job{ID: "b", Source: "lever"}, Job{ID: "c", Source: "lever"}
	december, january := time.Date(2026, 12, 31, 9, 0, 0, 0, time.UTC), time.Date(2027, 1, 1, 9, 0, 0, 0, time.UTC)
	recordJobEvents(mainList, nil, outcomes, nil, []Job{a, c}, december)
	recordJobEvents("software", nil, outcomes, nil, []Job{a}, december)
	recordJobEvents(mainList, []Job{b}, outcomes, []Job{a, c}, []Job{a, b}, january)
	if got, _ := eventsAfter(t, december, 0); got != "main:open:a main:open:c software:open:a" {
		t.Error(got)
	}
	if got, _ := eventsAfter(t, january, 0); got != "main:closed:c main:open:a main:open:b main:opened:b" {
		t.Error(got)
	}
}

func TestRestoreKeepsTheNewerRecord(t *testing.T) {
	publicFixture(t)
	root, staging := config.DataDir, t.TempDir()
	writeStore(filepath.Join(root, "job_events", "2026-12.jsonl"), []byte("one\ntwo\n"))
	writeStore(filepath.Join(staging, "job_events", "2026-12.jsonl"), []byte("one\n"))
	writeStore(filepath.Join(root, "job_events", "2027-01.jsonl"), []byte("three\n"))
	writeStore(filepath.Join(staging, "job_events", "2026-11.jsonl"), []byte("zero\n"))
	if err := keepJobEvents(root, staging); err != nil {
		t.Fatal(err)
	}
	for name, want := range map[string]string{"2026-11": "zero\n", "2026-12": "one\ntwo\n", "2027-01": "three\n"} {
		if data, _ := os.ReadFile(filepath.Join(staging, "job_events", name+".jsonl")); string(data) != want {
			t.Errorf("%s: %q", name, data)
		}
	}
}

func TestRecordIgnoresJobsOnlyKept(t *testing.T) {
	publicFixture(t)
	now, count := time.Now(), 0
	job := func(id, source string) Job { return Job{ID: id, Source: source, URL: "https://x.test/" + id} }
	scan := func(want, source, status string, observed, before, after []Job) {
		t.Helper()
		recordJobEvents(mainList, observed, []sourceOutcome{{Source: source, Status: status, Final: true, Jobs: observed}}, before, after, now)
		var got string
		if got, count = eventsAfter(t, now, count); got != want {
			t.Errorf("got  %s\nwant %s", got, want)
		}
	}
	a, b := job("a", "lever"), job("b", "lever")
	scan("main:open:a main:open:b", "lever", "success", []Job{a, b}, nil, []Job{a, b})
	scan("main:closed:b", "lever", "success", []Job{a}, []Job{a, b}, []Job{a})
	// Its closing was recorded but the list was not saved, or came from a backup.
	scan("", "lever", "partial", nil, []Job{a, b}, []Job{a, b})
	scan("", "lever", "success", []Job{a}, []Job{a, b}, []Job{a})
	// A new title gives a new ID, but the job is still posted.
	retitled := Job{ID: "a-baker", Source: "lever", URL: a.URL}
	scan("main:dropped:a", "lever", "success", []Job{retitled}, []Job{a}, nil)
	// A source with nothing open is still a known one.
	c := job("c", "lever")
	scan("main:opened:c", "lever", "success", []Job{c}, nil, []Job{c})

	x, y := job("x", "linkedin"), job("y", "linkedin")
	scan("main:open:x main:open:y", "linkedin", "partial", []Job{x, y}, []Job{c}, []Job{c, x, y})
	scan("", "linkedin", "partial", []Job{x}, []Job{c, x}, []Job{c, x}) // y is not in the restored list.
}

func TestInterruptedRestoreFindsTheRecord(t *testing.T) {
	publicFixture(t)
	root, staging := config.DataDir, t.TempDir()
	writeStore(filepath.Join(root, replacedPrefix+"1", "job_events", "2026-12.jsonl"), []byte("one\ntwo\n"))
	writeStore(filepath.Join(staging, "job_events", "2026-12.jsonl"), []byte("one\n"))
	writeStore(filepath.Join(root, restoreMarker), []byte("x"))
	if err := keepJobEvents(root, staging); err != nil {
		t.Fatal(err)
	}
	if data, _ := os.ReadFile(filepath.Join(staging, "job_events", "2026-12.jsonl")); string(data) != "one\ntwo\n" {
		t.Errorf("%q", data)
	}
}

func TestJobHistoryProblemsAcrossMonths(t *testing.T) {
	publicFixture(t)
	outcomes := []sourceOutcome{{Source: "lever", Status: "success", Final: true}}
	lastDay := time.Date(2026, 12, 31, 23, 59, 0, 0, time.UTC)
	recordJobEvents(mainList, nil, outcomes, nil, nil, lastDay)
	recordJobEvents("software", nil, outcomes, nil, nil, lastDay.Add(5*time.Minute))
	if got := jobHistoryProblems(JobStore{LastUpdated: lastDay}); len(got) != 0 {
		t.Error(got)
	}
	config.DataDir = t.TempDir()
	if len(jobHistoryProblems(JobStore{LastUpdated: processStart.Add(-time.Hour)})) != 0 || len(jobHistoryProblems(JobStore{LastUpdated: processStart.Add(time.Hour)})) != 1 {
		t.Error("a record that was never written")
	}
}
