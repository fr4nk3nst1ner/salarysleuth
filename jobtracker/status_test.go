package main

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"strings"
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
	if err := saveUsersUnsafe(&UserStoreData{Users: map[string]User{"boss": {Username: "boss", Role: "admin", PasswordHash: "x"}, "guest": {Username: "guest", Role: "user", PasswordHash: "x"}}}); err != nil {
		t.Fatal(err)
	}
	as := func(name, role string) *http.Request {
		request := httptest.NewRequest("GET", "/api/refresh/status", nil)
		if name != "" {
			token := createSession(name, role)
			t.Cleanup(func() { deleteSession(token) })
			request.AddCookie(&http.Cookie{Name: sessionCookieName, Value: token})
		}
		return request
	}
	for name, request := range map[string]*http.Request{"visitor": as("", ""), "user": as("guest", "user")} {
		response := httptest.NewRecorder()
		handleRefreshStatus(response, request)
		if strings.Contains(response.Body.String(), "lever") {
			t.Fatalf("%s can see source details: %s", name, response.Body)
		}
	}
	handleRefreshStatus(response, as("boss", "admin"))
	var data map[string]interface{}
	if err := json.Unmarshal(response.Body.Bytes(), &data); err != nil {
		t.Fatal(err)
	}
	if data["status"] != "partial" || data["source_summary"] != "lever: failed; saved jobs retained" {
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

func TestSourceHealthIsOnlyForAdmins(t *testing.T) {
	phase1Data(t)
	store := JobStore{Jobs: []Job{{ID: "a", Title: "Tester"}}, Sources: map[string]SourceHealth{"lever": {Status: "partial", Warnings: []sourceWarning{{Code: "board_removed", Board: "synthetic-board"}}}}}
	if err := saveJobStore(store); err != nil {
		t.Fatal(err)
	}
	if err := saveUsersUnsafe(&UserStoreData{Users: map[string]User{"boss": {Username: "boss", Role: "admin", PasswordHash: "x"}, "guest": {Username: "guest", Role: "user", PasswordHash: "x"}}}); err != nil {
		t.Fatal(err)
	}
	for _, public := range []http.HandlerFunc{handleIndex, handleAPIJobs} {
		response := httptest.NewRecorder()
		public(response, httptest.NewRequest("GET", "/", nil))
		if !strings.Contains(response.Body.String(), "Tester") || strings.Contains(response.Body.String(), "synthetic-board") {
			t.Fatal("job list missing, or source details shown to everyone")
		}
	}
	for name, want := range map[string]int{"": 401, "guest": 403, "boss": 200} {
		request := httptest.NewRequest("GET", "/api/admin/sources", nil)
		if name != "" {
			token := createSession(name, "")
			defer deleteSession(token)
			request.AddCookie(&http.Cookie{Name: sessionCookieName, Value: token})
		}
		response := httptest.NewRecorder()
		requireAdmin(handleAdminSources)(response, request)
		if response.Code != want || strings.Contains(response.Body.String(), "synthetic-board") != (want == 200) {
			t.Errorf("%q: %d %s", name, response.Code, response.Body)
		}
	}
}
