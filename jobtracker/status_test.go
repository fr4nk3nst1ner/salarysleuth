package main

import (
	"encoding/json"
	"errors"
	"net/http/httptest"
	"os"
	"os/exec"
	"testing"
)

func TestPhase1SearchStatusPreservesIncompleteResults(t *testing.T) {
	phase1Data(t)
	if err := saveUsersUnsafe(&UserStoreData{Users: map[string]User{"synthetic": {Username: "synthetic", Role: "user", PasswordHash: "synthetic-unused"}}}); err != nil {
		t.Fatal(err)
	}
	previous := searches
	searches = newSearchRegistry()
	t.Cleanup(func() { searches = previous })
	for _, status := range []string{"partial", "canceled"} {
		t.Run(status, func(t *testing.T) {
			run, err := searches.start("synthetic", "synthetic")
			if err != nil {
				t.Fatal(err)
			}
			searches.addSource(run.id, sourceOutcome{Source: "linkedin", Status: "success"}, []TaggedJob{{Job: Job{ID: "useful", Title: "Security Engineer"}}})
			searches.addSource(run.id, sourceOutcome{Source: "lever", Status: "failed"}, nil)
			if status == "canceled" {
				searches.cancelRun("synthetic", run.id)
			}
			searches.finish(run.id)
			response := searchRequest(handleSearchStatus, "GET", "/api/search/status", "synthetic", "")
			var data struct {
				Status  string      `json:"status"`
				Results []TaggedJob `json:"results"`
				Summary string      `json:"source_summary"`
			}
			if err := json.Unmarshal(response.Body.Bytes(), &data); err != nil {
				t.Fatal(err)
			}
			if data.Status != status || len(data.Results) != 1 || data.Summary == "" {
				t.Fatalf("incomplete search outcome/results lost: %s", response.Body.String())
			}
		})
	}
}

func TestPhase1ClientPolling(t *testing.T) {
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("Node is needed to execute the shipped dashboard polling regression")
	}
	if output, err := exec.Command(node, "testdata/status-ui.cjs").CombinedOutput(); err != nil {
		t.Fatalf("dashboard regression: %v\n%s", err, output)
	}
}

func TestPhase2ClientSafety(t *testing.T) {
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("Node is needed to execute shipped dashboard safety regression")
	}
	if output, err := exec.Command(node, "testdata/safety-ui.cjs").CombinedOutput(); err != nil {
		t.Fatalf("dashboard safety: %v\n%s", err, output)
	}
}

func TestPhase1RefreshStatusReportsCompletedFailure(t *testing.T) {
	phase1Data(t)
	previousFile := refreshStateFile
	refreshStateFile = ""
	t.Cleanup(func() { refreshStateFile = previousFile })
	// Exercise the persisted response contract without launching any scraper.
	stateFile := getRefreshStateFile()
	if err := os.WriteFile(stateFile, []byte(`{"status":"partial","source_summary":"lever: failed; saved jobs retained","message":"Refresh partial; saved jobs retained"}`), 0600); err != nil {
		t.Fatal(err)
	}
	response := httptest.NewRecorder()
	handleRefreshStatus(response, httptest.NewRequest("GET", "/api/refresh/status", nil))
	var data map[string]interface{}
	if err := json.Unmarshal(response.Body.Bytes(), &data); err != nil {
		t.Fatal(err)
	}
	if data["status"] != "partial" || data["source_summary"] == nil {
		t.Fatalf("completed refresh outcome hidden: %s", response.Body.String())
	}
}

func TestPhase1RefreshCompletionPersistsOutcomeWithoutCooldown(t *testing.T) {
	phase1Data(t)
	previousFile, previousResult := refreshStateFile, lastRefreshResult
	refreshStateFile, lastRefreshResult = "", nil
	t.Cleanup(func() { refreshStateFile, lastRefreshResult = previousFile, previousResult })
	store := JobStore{Sources: map[string]SourceHealth{"linkedin": {Status: "partial"}, "lever": {Status: "failed"}}}
	completeRefresh(store, errors.New("synthetic incomplete scan"))
	state := loadRefreshState()
	if state.Status != "partial" || state.SourceSummary == "" || !state.LastRefresh.IsZero() || !canRefreshToday() {
		t.Fatalf("incomplete refresh consumed cooldown or hid outcome: %+v", state)
	}
}
