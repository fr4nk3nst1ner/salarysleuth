package main

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"
)

func fakePay(t *testing.T, read func(links []string, found func(link, pay string)) error) {
	t.Helper()
	oldPages, oldKnown := payFromPages, knownPay
	knownPay = &payMemory{pay: map[string]string{}}
	payFromPages = func(_ context.Context, links []string, found func(link, pay string)) error { return read(links, found) }
	t.Cleanup(func() { payFromPages, knownPay = oldPages, oldKnown })
}

func TestRefreshAddsPostedPayOnce(t *testing.T) {
	publicFixture(t)
	var asked []string
	fakePay(t, func(links []string, found func(link, pay string)) error {
		asked = append(asked, links...)
		found("a", "$300,000 - $320,000")
		found("b", "")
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
	if strings.Join(asked, "") != "abc" || fresh[0].SalaryRange != "$300,000 - $320,000" || saved.Jobs[2].SalaryRange != fresh[0].SalaryRange || !saved.Jobs[1].PayChecked || saved.Jobs[0].PayChecked {
		t.Fatalf("asked %v, new %+v, saved %+v", asked, fresh, saved.Jobs)
	}
	knownPay = &payMemory{pay: map[string]string{}}
	asked = nil
	addPostedPay(context.Background(), store, nil)
	if strings.Join(asked, "") != "c" {
		t.Fatalf("pages read again: %v", asked)
	}
}

func TestSearchShowsPostedPay(t *testing.T) {
	publicFixture(t)
	fakePay(t, func(links []string, found func(link, pay string)) error {
		for _, link := range links {
			found(link, "$65 - $125/hr")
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
		return TaggedJob{Job: Job{Source: source, Company: company, Title: title, International: abroad}}
	}
	kept := dropRepeats([]TaggedJob{job("linkedin", "Anthropic", "Red Team  Engineer", false), job("greenhouse", "anthropic", "red team engineer", false),
		job("linkedin", "Toast", "Red Team Engineer", false), job("linkedin", "Wiz", "Researcher", false), job("greenhouse", "Wiz", "Researcher", true)})
	if len(kept) != 4 || kept[0].Job.Source != "greenhouse" {
		t.Fatalf("%+v", kept)
	}
}
