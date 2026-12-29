package main

import (
	"context"
	"encoding/json"
	"os"
	"strings"
	"testing"
)

func TestPhase2RemovedBoardRetainsSavedJobs(t *testing.T) {
	phase1Data(t)
	executable, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("SALARYSLEUTH_BIN", executable)
	t.Setenv("PHASE1_FAKE_SCRAPER", "removed")
	outcome := scanSource(context.Background(), "synthetic", 1, "greenhouse")
	if outcome.Status != "success" || len(outcome.Warnings) != 1 {
		t.Fatalf("removed-board protocol rejected: %+v", outcome)
	}
	before := JobStore{Jobs: []Job{{ID: "removed", Source: "greenhouse", Company: "Notion"}, {ID: "closed", Source: "greenhouse", Company: "Live Company"}}}
	_, after := mergeSourceResults(before, []sourceOutcome{outcome})
	retained := false
	for _, job := range after.Jobs {
		if job.ID == "removed" {
			retained = true
		}
		if job.ID == "closed" {
			t.Fatal("covered company did not retire")
		}
	}
	if !retained || !strings.Contains(sourceSummary(after), "no longer tracked: notion") {
		t.Fatal("removed coverage hidden or saved jobs erased")
	}
}

func TestPhase1MissingBoardRetainsItsJobsAndAllowsOtherRetirement(t *testing.T) {
	before := JobStore{Jobs: []Job{
		{ID: "missing-board-job", Source: "greenhouse", Company: "Missing Company"},
		{ID: "closed-live-board-job", Source: "greenhouse", Company: "Live Company"},
		{ID: "unknown-legacy-company", Source: "greenhouse"},
	}}
	var outcome sourceOutcome
	if err := json.Unmarshal([]byte(`{"version":1,"source":"greenhouse","status":"success","final":true,"jobs":[],"warnings":[{"code":"board_not_found","board":"missing-company","company":"Missing Company"}]}`), &outcome); err != nil {
		t.Fatal(err)
	}
	_, after := mergeSourceResults(before, []sourceOutcome{outcome})
	ids := map[string]bool{}
	for _, job := range after.Jobs {
		ids[job.ID] = true
	}
	if len(ids) != 2 || !ids["missing-board-job"] || !ids["unknown-legacy-company"] || ids["closed-live-board-job"] {
		t.Fatalf("wrong retirement under missing-board warning: %+v", ids)
	}
	if err := outcomeError([]sourceOutcome{outcome}); err != nil {
		t.Fatalf("configuration warning degraded usable source: %v", err)
	}
	if after.Sources["greenhouse"].Status != "success" || !strings.Contains(sourceSummary(after), "configuration warning: missing boards missing-company") {
		t.Fatalf("configuration warning hidden or classified as failure: %s", sourceSummary(after))
	}
}

func TestPhase1MissingBoardWarningsSurviveEveryRefreshPass(t *testing.T) {
	phase1Data(t)
	previous := appConfig
	appConfig = getDefaultConfig()
	t.Cleanup(func() { appConfig = previous })
	if err := saveJobStore(JobStore{Jobs: []Job{{ID: "missing", Source: "greenhouse", Company: "Missing Company", Title: "Security Engineer"}, {ID: "closed", Source: "greenhouse", Company: "Live Company", Title: "Security Engineer"}}}); err != nil {
		t.Fatal(err)
	}
	pass := 0
	scan := func(context.Context, string, int) []sourceOutcome {
		pass++
		outcomes := []sourceOutcome{{Source: "greenhouse", Status: "success", Final: true}, {Source: "lever", Status: "success", Final: true}, {Source: "linkedin", Status: "success", Final: true}, {Source: "ashby", Status: "success", Final: true}}
		if pass == 1 {
			outcomes[0].Warnings = []sourceWarning{{Code: "board_not_found", Board: "missing-company", Company: "Missing Company"}}
		}
		return outcomes
	}
	_, after, err := refreshWith(context.Background(), scan, 3, 0)
	if err != nil || len(after.Jobs) != 1 || after.Jobs[0].ID != "missing" || len(after.Sources["greenhouse"].Warnings) != 1 {
		t.Fatalf("warning was hidden by later passes: %+v err=%v", after, err)
	}
	stored, err := readJobStore()
	if err != nil || len(stored.Sources["greenhouse"].Warnings) != 1 {
		t.Fatal("warning not persisted")
	}
}
