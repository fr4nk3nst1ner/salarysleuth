package main

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// The test executable doubles as a local scraper, with no network or credentials.
func TestMain(m *testing.M) {
	if mode := os.Getenv("PHASE1_FAKE_SCRAPER"); mode != "" {
		source := "linkedin"
		for i, arg := range os.Args {
			if arg == "-source" && i+1 < len(os.Args) {
				source = os.Args[i+1]
			}
		}
		event := sourceOutcome{Version: 1, Source: source, Status: "partial", Jobs: []Job{{Company: "Synthetic Labs", Title: "Security Engineer", URL: "https://example.test/1", Source: source}}}
		switch mode {
		case "failed":
			os.Exit(1)
		case "empty":
			event.Status = "success"
			event.Final = true
			event.Jobs = nil
		case "held-empty":
			os.WriteFile(os.Getenv("ALERT_SCAN_READY")+"."+source, []byte("ready"), 0600)
			deadline := time.Now().Add(5 * time.Second)
			for {
				if _, err := os.Stat(os.Getenv("ALERT_SCAN_RELEASE")); err == nil {
					break
				}
				if time.Now().After(deadline) {
					os.Exit(2)
				}
				time.Sleep(time.Millisecond)
			}
			event.Status, event.Final, event.Jobs = "success", true, nil
		case "success":
			event.Status = "success"
			event.Final = true
		case "final-canceled":
			event.Status = "canceled"
			event.Final = true
		case "warning":
			event.Status, event.Final = "success", true
			event.Warnings = []sourceWarning{{Code: "board_not_found", Board: "missing-company", Company: "Missing Company"}}
		case "removed":
			event.Status, event.Final = "success", true
			event.Warnings = []sourceWarning{{Code: "board_removed", Board: "notion", Company: "Notion"}}
		}
		json.NewEncoder(os.Stdout).Encode(event)
		if mode == "canceled" {
			os.WriteFile(os.Getenv("PHASE1_READY_FILE"), []byte("ready"), 0600)
			time.Sleep(time.Minute)
		}
		if mode == "final-canceled" {
			os.Exit(130)
		}
		if mode == "partial" {
			os.Exit(1)
		}
		os.Exit(0)
	}
	os.Exit(m.Run())
}

func TestPhase1SourceProtocol(t *testing.T) {
	phase1Data(t)
	executable, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("SALARYSLEUTH_BIN", executable)
	for _, mode := range []string{"success", "empty", "partial", "failed", "final-canceled", "warning"} {
		t.Run(mode, func(t *testing.T) {
			t.Setenv("PHASE1_FAKE_SCRAPER", mode)
			got := scanSource(context.Background(), "synthetic", 1, "lever")
			want := mode
			if mode == "empty" || mode == "warning" {
				want = "success"
			}
			if mode == "final-canceled" {
				want = "canceled"
			}
			if got.Status != want {
				t.Fatalf("status %s, want %s", got.Status, want)
			}
			if mode == "warning" && (len(got.Warnings) != 1 || got.Warnings[0].Board != "missing-company") {
				t.Fatal("warning lost across CLI/tracker protocol")
			}
			if mode == "success" || mode == "partial" {
				if len(got.Jobs) != 1 || got.Jobs[0].Source != "lever" || got.Jobs[0].ID == "" {
					t.Fatal("partial job/provenance lost")
				}
			}
		})
	}
	t.Setenv("PHASE1_FAKE_SCRAPER", "canceled")
	ready := filepath.Join(t.TempDir(), "ready")
	t.Setenv("PHASE1_READY_FILE", ready)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	result := make(chan sourceOutcome, 1)
	go func() { result <- scanSource(ctx, "synthetic", 1, "linkedin") }()
	deadline := time.NewTimer(10 * time.Second)
	defer deadline.Stop()
	ticker := time.NewTicker(5 * time.Millisecond)
	defer ticker.Stop()
	for {
		select {
		case <-deadline.C:
			t.Fatal("fake scraper did not become ready")
		case <-ticker.C:
			if _, err := os.Stat(ready); err == nil {
				cancel()
				got := <-result
				if got.Status != "canceled" || len(got.Jobs) != 1 {
					t.Fatal("cancellation lost partial data")
				}
				return
			}
		}
	}
}

func TestPhase1CoverageControlsRetirement(t *testing.T) {
	for _, status := range []string{"success", "partial", "failed", "canceled"} {
		t.Run(status, func(t *testing.T) {
			before := JobStore{Jobs: []Job{{ID: "old", Source: "linkedin"}, {ID: "other", Source: "lever"}, {ID: "legacy"}}, Sources: map[string]SourceHealth{"linkedin": {Status: "success", LastSuccess: time.Unix(100, 0)}}}
			_, after := mergeSourceResults(before, []sourceOutcome{{Source: "linkedin", Status: status, Final: true}})
			want := 3
			if status == "success" {
				want = 2
			}
			if len(after.Jobs) != want {
				t.Fatalf("%s left %d jobs; expected %d", status, len(after.Jobs), want)
			}
			if status != "success" && after.Sources["linkedin"].LastSuccess != time.Unix(100, 0) {
				t.Fatal("lost last-good timestamp")
			}
		})
	}
	before := JobStore{Jobs: []Job{{ID: "old", Source: "linkedin"}}}
	newJobs, after := mergeSourceResults(before, []sourceOutcome{{Source: "linkedin", Status: "partial", Final: true, Jobs: []Job{{ID: "new", Source: "linkedin"}}}})
	if len(newJobs) != 1 || len(after.Jobs) != 2 {
		t.Fatal("partial new results must be added while old results survive")
	}
}

func TestPhase1RefreshFailureAndDamagedStore(t *testing.T) {
	phase1Data(t)
	old := appConfig
	appConfig = getDefaultConfig()
	t.Cleanup(func() { appConfig = old })
	if err := saveJobStore(JobStore{Jobs: []Job{{ID: "saved", Source: "linkedin", Title: "Security Engineer"}}}); err != nil {
		t.Fatal(err)
	}
	fake := func(context.Context, string, int) []sourceOutcome {
		return []sourceOutcome{{Source: "linkedin", Status: "partial", Final: true, Jobs: []Job{{ID: "new", Source: "linkedin", Title: "Security Engineer"}}}, {Source: "lever", Status: "success", Final: true}, {Source: "greenhouse", Status: "failed", Final: true}}
	}
	_, store, err := refreshWith(context.Background(), fake, 1, 0)
	if err == nil || len(store.Jobs) != 2 || !strings.Contains(sourceSummary(store), "stale") {
		t.Fatal("refresh lost data or hid failure")
	}
	if len(loadJobStore().Jobs) != 2 {
		t.Fatal("preserved/partial jobs not saved")
	}
	file := filepath.Join(config.DataDir, "jobs.json")
	os.WriteFile(file, []byte("broken"), 0600)
	if _, _, err := refreshWith(context.Background(), fake, 1, 0); err == nil {
		t.Fatal("damaged jobs must reject refresh")
	}
	data, _ := os.ReadFile(file)
	if string(data) != "broken" {
		t.Fatal("damaged jobs overwritten")
	}
}

func TestPhase1BootstrapAndOpenMode(t *testing.T) {
	phase1Data(t)
	if authenticationMode() != "setup" || !strings.HasPrefix(webListenAddress(), "127.0.0.1:") {
		t.Fatal("unsafe fresh setup")
	}
	t.Setenv("WEB_OPEN_MODE", "true")
	if authenticationMode() != "open" || !strings.HasPrefix(webListenAddress(), "127.0.0.1:") {
		t.Fatal("explicit open mode must default to loopback")
	}
	t.Setenv("WEB_USERNAME", "synthetic-admin")
	t.Setenv("WEB_PASSWORD", "synthetic-password")
	seedAdminUser()
	if authenticationMode() != "login" {
		t.Fatal("existing env bootstrap not supported")
	}
	os.WriteFile(userStoreFile(), []byte("broken"), 0600)
	seedAdminUser()
	if authenticationMode() != "unavailable" {
		t.Fatal("open mode or bootstrap ignored damage")
	}
	data, _ := os.ReadFile(userStoreFile())
	if string(data) != "broken" {
		t.Fatal("bootstrap overwrote damaged user storage")
	}
}

func TestPhase1PersistedLoginAndDamage(t *testing.T) {
	phase1Data(t)
	t.Setenv("WEB_USERNAME", "synthetic-admin")
	t.Setenv("WEB_PASSWORD", "synthetic-password")
	seedAdminUser()
	t.Setenv("WEB_USERNAME", "")
	t.Setenv("WEB_PASSWORD", "")
	response := httptest.NewRecorder()
	handleLoginAPI(response, httptest.NewRequest("POST", "/api/auth/login", strings.NewReader(`{"username":"synthetic-admin","password":"synthetic-password"}`)))
	if response.Code != 200 || len(response.Result().Cookies()) == 0 {
		t.Fatal("persisted account login failed")
	}
	cookie := response.Result().Cookies()[0]
	defer deleteSession(cookie.Value)
	request := httptest.NewRequest("GET", "/protected", nil)
	request.AddCookie(cookie)
	protected := requireAdmin(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(204) })
	response = httptest.NewRecorder()
	protected(response, request)
	if response.Code != 204 {
		t.Fatal("existing admin session rejected")
	}
	os.WriteFile(userStoreFile(), []byte("broken"), 0600)
	response = httptest.NewRecorder()
	protected(response, request)
	if response.Code != 503 {
		t.Fatal("damaged store did not fail closed for existing session")
	}
}

func TestPhase1ScheduledPartialResults(t *testing.T) {
	phase1Data(t)
	executable, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("SALARYSLEUTH_BIN", executable)
	t.Setenv("PHASE1_FAKE_SCRAPER", "partial")
	previous := appConfig
	appConfig = getDefaultConfig()
	t.Cleanup(func() { appConfig = previous })
	saveJobStore(JobStore{Jobs: []Job{{ID: "saved", Source: "linkedin", Title: "Security Engineer"}}})
	for _, scan := range []func() ([]Job, error){runScheduledDefaultScan, func() ([]Job, error) { return runScheduledCustomScan("synthetic") }} {
		jobs, err := scan()
		if err == nil || len(jobs) == 0 {
			t.Fatal("scheduled scan lost partial jobs or failure status")
		}
	}
	ensureAlertsDir()
	if err := saveUsersUnsafe(&UserStoreData{Users: map[string]User{"synthetic": {Username: "synthetic", Role: "user", PasswordHash: "synthetic-unused"}}}); err != nil {
		t.Fatal(err)
	}
	cfg := UserAlertConfig{Schedules: []ScheduledScan{{ID: "synthetic", Name: "Synthetic", Type: "custom", Query: "synthetic"}}}
	if err := saveUserAlerts("synthetic", cfg); err != nil {
		t.Fatal(err)
	}
	cfg = loadUserAlerts("synthetic")
	executeScheduledScan("synthetic", cfg, 0) // Telegram is disabled; no outbound request.
	if !strings.Contains(loadUserAlerts("synthetic").Schedules[0].LastResult, "Incomplete scan") {
		t.Fatal("scheduled failure presented as healthy empty search")
	}
	if len(loadJobStore().Jobs) != 1 {
		t.Fatal("scheduled scan erased saved jobs")
	}
}
