package main

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

func fakePay(t *testing.T, read func(links []string, found func(link string, read posting)) error) {
	t.Helper()
	oldPages, oldKnown, oldTried := payFromPages, knownPay, payTried
	knownPay = &payMemory{pay: map[string]posting{}}
	payTried = make(map[string]time.Time)
	payFromPages = func(_ context.Context, links []string, found func(link string, read posting)) error {
		return read(links, found)
	}
	t.Cleanup(func() { payFromPages, knownPay, payTried = oldPages, oldKnown, oldTried })
}

func TestRefreshAddsPostedPayOnce(t *testing.T) {
	publicFixture(t)
	var asked []string
	fakePay(t, func(links []string, found func(link string, read posting)) error {
		asked = append(asked, links...)
		found("a", posting{Pay: "$300,000 - $320,000"})
		found("b", posting{Pay: ""})
		return errors.New("LinkedIn is refusing requests")
	})
	now := time.Now()
	store := JobStore{Jobs: []Job{
		{ID: "c", URL: "c", Source: "linkedin", FirstSeen: now.Add(-3 * time.Hour)},
		{ID: "b", URL: "b", Source: "linkedin", FirstSeen: now.Add(-2 * time.Hour)},
		{ID: "a", URL: "a", Source: "linkedin", FirstSeen: now},
		{ID: "paid", URL: "paid", Source: "linkedin", SalaryRange: "$1"},
		{ID: "board", URL: "board", Source: "lever"},
	}}
	if err := saveJobStore(store); err != nil {
		t.Fatal(err)
	}
	fresh, store := addPostedPay(context.Background(), store, []Job{{ID: "a", URL: "a", Source: "linkedin"}})
	saved, _ := readJobStore()
	if strings.Join(asked, "") != "abcpaid" || fresh[0].SalaryRange != "$300,000 - $320,000" || saved.Jobs[2].SalaryRange != fresh[0].SalaryRange || !saved.Jobs[1].PayChecked || saved.Jobs[0].PayChecked {
		t.Fatalf("asked %v, new %+v, saved %+v", asked, fresh, saved.Jobs)
	}
	knownPay = &payMemory{pay: map[string]posting{}}
	asked = nil
	addPostedPay(context.Background(), store, nil)
	if strings.Join(asked, "") != "cpaid" {
		t.Fatalf("pages read again: %v", asked)
	}
}

func TestSearchShowsPostedPay(t *testing.T) {
	publicFixture(t)
	fakePay(t, func(links []string, found func(link string, read posting)) error {
		for _, link := range links {
			found(link, posting{Pay: "$65 - $125/hr"})
		}
		return nil
	})
	var scopes []scanScope
	customSearchSource = func(ctx context.Context, query string, _ int, source string) sourceOutcome {
		if source == "linkedin" {
			scopes = append(scopes, scopeOf(ctx))
		}
		return sourceOutcome{Source: source, Status: "success", Final: true, Jobs: []Job{{ID: source, URL: "u-" + source, Title: query, Source: source}}}
	}
	guest := &visitor{address: "192.0.2.1"}
	for i, body := range []string{`{"query":"nurse|doctor|vet"}`, `{"query":"nurse doctor vet"}`, `{"query":"nurse doctor vet","international":true}`} {
		_, reply := guest.call(allowGuest(handleCustomSearch), "POST", "/api/search", body)
		run := searches.runs[fmt.Sprint(reply["run_id"])]
		<-run.done
		if run.query != "nurse doctor vet" || reply["cached"] != (i == 1) {
			t.Fatalf("search %d: %q %v", i, run.query, reply)
		}
		paid := 0
		for _, job := range run.results {
			if job.Job.SalaryRange == "$65 - $125/hr" {
				paid++
			}
		}
		if paid != 1 {
			t.Fatalf("search %d shows %d paid jobs: %+v", i, paid, run.results)
		}
	}
	if len(scopes) != 2 || scopes[0].international || !scopes[1].international {
		t.Fatalf("scopes %+v", scopes)
	}
}

func TestPublicPayReadsAreLimited(t *testing.T) {
	publicFixture(t)
	allowed := 0
	for i := 0; i < 700; i++ {
		if payReadAllowed(true) {
			allowed++
		}
	}
	if allowed != 600 || !payReadAllowed(false) {
		t.Fatalf("%d public reads", allowed)
	}
}

func TestLinkedInJobsKeepTheirIdentity(t *testing.T) {
	now := time.Now()
	const link = "https://www.linkedin.com/jobs/view/red-teamer-at-x-4487980196"
	before := JobStore{Jobs: []Job{
		{ID: "old-id", URL: link + "?position=8", Source: "linkedin", SalaryRange: noPay, FirstSeen: now.Add(-72 * time.Hour), LastSeen: now},
		{ID: "copy", URL: link + "?position=2", Source: "linkedin", FirstSeen: now, LastSeen: now},
		{ID: "recent", URL: "r", Source: "linkedin", LastSeen: now.Add(-3 * 24 * time.Hour)},
		{ID: "stale", URL: "s", Source: "linkedin", LastSeen: now.Add(-15 * 24 * time.Hour)},
	}}
	fresh, after := mergeSourceResults(before, []sourceOutcome{{Source: "linkedin", Status: "success", Final: true, Jobs: []Job{{ID: "new-id", URL: link, Source: "linkedin", International: true}}}})
	var ids []string
	for _, job := range after.Jobs {
		ids = append(ids, job.ID)
	}
	if len(fresh) != 0 || len(ids) != 2 || ids[1] != "recent" || (ids[0] != "old-id" && ids[0] != "copy") || after.Jobs[0].SalaryRange != "" || !after.Jobs[0].International {
		t.Fatalf("new %v, kept %v: %+v", fresh, ids, after.Jobs)
	}
}

func TestCompanyListingReplacesLinkedInCopy(t *testing.T) {
	job := func(source, company, title string, abroad bool) TaggedJob {
		return TaggedJob{Job: Job{Source: source, Company: company, Title: title, International: abroad, LastSeen: time.Now()}}
	}
	kept := dropRepeats([]TaggedJob{job("linkedin", "Anthropic", "Red Team  Engineer", false), job("greenhouse", "anthropic", "red team engineer", false),
		job("linkedin", "Toast", "Red Team Engineer", false), job("linkedin", "Wiz", "Researcher", false), job("greenhouse", "Wiz", "Researcher", true)})
	closed := job("greenhouse", "Notion", "Red Teamer", false)
	closed.Job.LastSeen = time.Now().Add(-10 * 24 * time.Hour)
	if len(dropRepeats([]TaggedJob{closed, job("linkedin", "Notion", "Red Teamer", false)})) != 2 {
		t.Fatal("an old board listing hides a live job")
	}
	if len(kept) != 4 || kept[0].Job.Source != "greenhouse" {
		t.Fatalf("%+v", kept)
	}
}

func TestJobsKeepSeparateIdentities(t *testing.T) {
	long := strings.Repeat("Senior Offensive Security Engineer ", 4)
	id := func(source, url string) string {
		return generateJobID(Job{Company: "Anthropic", Title: long, Source: source, URL: url})
	}
	if id("greenhouse", "https://x.test/jobs/1") == id("greenhouse", "https://x.test/jobs/2") || len(id("greenhouse", "https://x.test/jobs/1")) != 100 {
		t.Fatal("two board jobs share an ID")
	}
	const view = "linkedin.com/jobs/view/"
	if id("linkedin", "https://www."+view+"red-teamer-at-x-4487980196?position=8") != "linkedin-4487980196" || id("linkedin", "https://uk."+view+"red-team-lead-remote-at-x-4487980196/") != "linkedin-4487980196" {
		t.Fatal("one posting has two IDs")
	}
	// An edited title or place updates the saved job instead of announcing it again.
	before := JobStore{Jobs: []Job{{ID: "old", Title: "Red Teamer", Location: "Zürich", International: true, URL: "https://www." + view + "red-teamer-at-x-4487980196?a=1", Source: "linkedin", LastSeen: time.Now()}}}
	fresh, after := processJobs([]Job{{ID: "linkedin-4487980196", Title: "Red Team Lead", Location: "Austin, TX", URL: "https://www." + view + "red-team-lead-at-x-4487980196", Source: "linkedin"}}, before)
	if len(fresh) != 0 || len(after.Jobs) != 1 || after.Jobs[0].ID != "old" || after.Jobs[0].Location != "Austin, TX" || after.Jobs[0].International {
		t.Fatalf("new %v, saved %+v", fresh, after.Jobs)
	}
}

func TestOldLinkedInJobsExpireAfterPartialScans(t *testing.T) {
	now := time.Now()
	before := JobStore{Jobs: []Job{{ID: "closed", URL: "c", Source: "linkedin", LastSeen: now.Add(-20 * 24 * time.Hour)}, {ID: "recent", URL: "r", Source: "linkedin", LastSeen: now.Add(-24 * time.Hour)}}}
	_, after := mergeSourceResults(before, []sourceOutcome{{Source: "linkedin", Status: "partial", Final: true, Jobs: []Job{{ID: "seen", URL: "s", Source: "linkedin"}}}})
	if len(after.Jobs) != 2 {
		t.Fatalf("kept %+v", after.Jobs)
	}
	_, after = mergeSourceResults(before, []sourceOutcome{{Source: "linkedin", Status: "failed", Final: true}})
	if len(after.Jobs) != 2 {
		t.Fatal("a failed scan removed jobs")
	}
}

func TestAlertsMatchThePage(t *testing.T) {
	now := time.Now()
	jobs := alertable([]Job{{Title: "A", Company: "X", Source: "linkedin", LastSeen: now}, {Title: "A", Company: "X", Source: "lever", LastSeen: now}, {Title: "B", Company: "X", Source: "lever", LastSeen: now, International: true}})
	if len(jobs) != 1 || jobs[0].Source != "lever" {
		t.Fatalf("%+v", jobs)
	}
}

func TestPayReadsAreCountedAndTakeTurns(t *testing.T) {
	publicFixture(t)
	var batches []int
	fakePay(t, func(links []string, found func(link string, read posting)) error {
		batches = append(batches, len(links))
		for _, link := range links {
			found(link, posting{Pay: "$100,000"})
		}
		return nil
	})
	jobs := make([]Job, 40)
	for i := range jobs {
		jobs[i] = Job{Source: "linkedin", URL: fmt.Sprint("job", i)}
	}
	counted := 0
	findPostedPay(context.Background(), jobs, time.Minute, func() bool { counted++; return true }, func(string, posting) {})
	if fmt.Sprint(batches) != "[15 15 10]" || counted < 40 || counted > 45 {
		t.Fatalf("batches %v, counted %d", batches, counted)
	}
	payTurn <- struct{}{} // Someone else is reading.
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Millisecond)
	defer cancel()
	findPostedPay(ctx, []Job{{Source: "linkedin", URL: "other"}}, time.Minute, func() bool { t.Error("counted while waiting"); return true }, func(string, posting) {})
	<-payTurn
}

func TestSearchNeedsRealWords(t *testing.T) {
	publicFixture(t)
	guest := &visitor{address: "192.0.2.1"}
	for _, query := range []string{`\"\"\"`, "|||a", "- - -", "ab"} {
		if code, _ := guest.call(allowGuest(handleCustomSearch), "POST", "/api/search", `{"query":"`+query+`"}`); code != 400 {
			t.Errorf("%q: %d", query, code)
		}
	}
}

// Every progress event repeats all jobs, so only the latest may stay in memory.
func TestScanKeepsOnlyTheLatestEvent(t *testing.T) {
	script := filepath.Join(t.TempDir(), "scraper")
	jobs := strings.TrimSuffix(strings.Repeat(`{"company":"C","title":"Security Engineer","url":"https://example.test/`+strings.Repeat("x", 200)+`"},`, 2000), ",")
	os.WriteFile(script+".json", []byte(`{"version":1,"source":"lever","status":"partial","final":false,"jobs":[`+jobs+"]}\n"), 0600)
	os.WriteFile(script, []byte("#!/bin/sh\ni=0\nwhile [ $i -lt 200 ]; do cat \"$0.json\"; i=$((i+1)); done\nsed 's/partial/success/;s/false/true/' \"$0.json\"\n"), 0700)
	t.Setenv("SALARYSLEUTH_BIN", script)
	var peak uint64
	stop, stopped := make(chan struct{}), make(chan struct{})
	go func() {
		defer close(stopped)
		for {
			var m runtime.MemStats
			runtime.ReadMemStats(&m)
			if m.HeapAlloc > peak {
				peak = m.HeapAlloc
			}
			select {
			case <-stop:
				return
			case <-time.After(5 * time.Millisecond):
			}
		}
	}()
	outcome := scanSource(context.Background(), "security", 1, "lever")
	close(stop)
	<-stopped
	if outcome.Status != "success" || len(outcome.Jobs) != 2000 || peak > 60<<20 {
		t.Fatalf("%s, %d jobs, peak %d MB for 110 MB of output", outcome.Status, len(outcome.Jobs), peak>>20)
	}
}

func TestPayIsReadSteadilyInUsefulOrder(t *testing.T) {
	publicFixture(t)
	var asked []string
	fakePay(t, func(links []string, found func(link string, read posting)) error {
		asked = append(asked, links...)
		for _, link := range links {
			found(link, posting{Pay: "$100,000"})
		}
		return nil
	})
	now := time.Now()
	jobs := []Job{
		{ID: "abroad", URL: "abroad", Source: "linkedin", International: true, FirstSeen: now, LastSeen: now},
		{ID: "copy", URL: "copy", Company: "X", Title: "T", Source: "linkedin", FirstSeen: now, LastSeen: now},
		{ID: "board", URL: "board", Company: "X", Title: "T", Source: "lever", LastSeen: now},
	}
	for i := 0; i < 14; i++ {
		jobs = append(jobs, Job{ID: fmt.Sprint(i), URL: fmt.Sprint(i), Source: "linkedin", FirstSeen: now.Add(-time.Duration(i+1) * time.Hour), LastSeen: now})
	}
	if err := saveJobStore(JobStore{Jobs: jobs}); err != nil {
		t.Fatal(err)
	}
	readSomePay()
	if len(asked) != payTurnPages || asked[0] != "0" || asked[13] != "13" {
		t.Fatalf("asked %v", asked)
	}
	readSomePay()
	readSomePay()
	store, _ := readJobStore()
	if len(asked) != 16 || len(payOrder(store.Jobs)) != 0 {
		t.Fatalf("asked %d, left %d", len(asked), len(payOrder(store.Jobs)))
	}
}

func TestOldNotAvailableJobsStillNeedPay(t *testing.T) {
	jobs := []Job{{Source: "linkedin", URL: "old", SalaryRange: noPay}}
	if !needsPay(jobs[0]) {
		t.Fatal("an older job is never read")
	}
	setPostedPay(jobs, map[string]posting{"old": {}})
	if needsPay(jobs[0]) || jobs[0].SalaryRange != "" {
		t.Fatalf("%+v", jobs[0])
	}
}

func TestUnreadablePagesDoNotBlockTheRest(t *testing.T) {
	publicFixture(t)
	asked := make(map[string]int)
	fakePay(t, func(links []string, found func(link string, read posting)) error {
		for _, link := range links {
			if asked[link]++; !strings.HasPrefix(link, "bad") {
				found(link, posting{Pay: "$100,000"})
			}
		}
		return nil
	})
	now := time.Now()
	var jobs []Job
	for i := 0; i < payTurnPages+5; i++ { // The unreadable ones come first.
		for kind, age := range map[string]time.Duration{"bad": time.Hour, "good": 2 * time.Hour} {
			id := fmt.Sprint(kind, i)
			jobs = append(jobs, Job{ID: id, URL: id, Source: "linkedin", FirstSeen: now.Add(-age), LastSeen: now})
		}
	}
	if err := saveJobStore(JobStore{Jobs: jobs}); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 6; i++ {
		readSomePay()
	}
	store, _ := readJobStore()
	if left := len(payOrder(store.Jobs)); left != payTurnPages+5 || asked["bad0"] != 1 || asked["good0"] != 1 {
		t.Fatalf("%d left, asked %v", left, asked)
	}
	payTried["bad0"] = now.Add(-unreadPayRest)
	readSomePay()
	if asked["bad0"] != 2 || asked["bad1"] != 1 {
		t.Fatalf("a rested page was not tried again: %v", asked)
	}
}

// A long line must not end the reading early, and one past the limit must stop
// the program instead of waiting for it.
func TestLongPayLines(t *testing.T) {
	run := func(rest string) (int, error) {
		script := filepath.Join(t.TempDir(), "scraper")
		page := `{"url":"https://example.test/1","pay":"$1"}` + "\n"
		long := `{"url":"https://example.test/2","pay":"` + strings.Repeat("x", 100_000) + `"}` + "\n"
		os.WriteFile(script+".json", []byte(page+long+page), 0600)
		os.WriteFile(script, []byte("#!/bin/sh\ncat >/dev/null\ncat \"$0.json\"\n"+rest), 0700)
		t.Setenv("SALARYSLEUTH_BIN", script)
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		pages := 0
		err := readPostedPay(ctx, []string{"https://example.test/1"}, func(string, posting) { pages++ })
		return pages, err
	}
	if pages, err := run(""); pages != 3 || err != nil {
		t.Errorf("read %d of 3 pages: %v", pages, err)
	}
	// One endless line.
	if pages, err := run("exec tr '\\0' x </dev/zero\n"); pages != 3 || !errors.Is(err, bufio.ErrTooLong) {
		t.Errorf("read %d of 3 pages before a line that is too long: %v", pages, err)
	}
}
