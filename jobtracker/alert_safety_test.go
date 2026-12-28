package main

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func alertFixture(t *testing.T) UserAlertConfig {
	t.Helper()
	phase1Data(t)
	seedWorkflowUsers(t)
	ensureAlertsDir()
	cfg := UserAlertConfig{Telegram: TelegramAlertConfig{Enabled: true, Verified: true, BotToken: "synthetic-A", ChatID: "synthetic-A"}, Schedules: []ScheduledScan{
		{ID: "one", Name: "First", Type: "custom", Query: "synthetic", Enabled: true},
		{ID: "two", Name: "Second", Type: "custom", Query: "synthetic", Enabled: true},
	}}
	if err := saveUserAlerts("alice", cfg); err != nil {
		t.Fatal(err)
	}
	return loadUserAlerts("alice")
}

func TestAlertSafetyDamagedFileNeverBecomesEmpty(t *testing.T) {
	for _, data := range []string{`broken`, `null`, `{}`, `{"telegram":null,"schedules":[]}`, `{"telegram":{},"schedules":"bad"}`} {
		t.Run(data, func(t *testing.T) {
			alertFixture(t)
			if err := os.WriteFile(userAlertFile("alice"), []byte(data), 0600); err != nil {
				t.Fatal(err)
			}
			for _, handler := range []http.HandlerFunc{handleAlertsConfig, handleSchedules, handleDeleteSchedule, handleTestTelegram} {
				r := searchRequest(handler, "POST", "/synthetic", "alice", `{"id":"one","name":"Changed","type":"custom","query":"synthetic","hour":9}`)
				if r.Code < 400 {
					t.Errorf("damaged settings reported success: %d %s", r.Code, r.Body.String())
				}
				got, _ := os.ReadFile(userAlertFile("alice"))
				if string(got) != data {
					t.Fatalf("damaged file overwritten: %s", got)
				}
			}
			r := searchRequest(handleAlertsConfig, "GET", "/synthetic", "alice", "")
			if r.Code < 400 {
				t.Fatal("damaged load reported healthy settings")
			}
		})
	}
}

func TestAlertSafetyExistingFilePermissions(t *testing.T) {
	alertFixture(t)
	if err := os.Chmod(userAlertFile("alice"), 0644); err != nil {
		t.Fatal(err)
	}
	r := searchRequest(handleAlertsConfig, "GET", "/synthetic", "alice", "")
	if r.Code != 200 {
		t.Fatal(r.Body.String())
	}
	info, _ := os.Stat(userAlertFile("alice"))
	if info.Mode().Perm() != 0600 {
		t.Fatalf("token file mode %o", info.Mode().Perm())
	}
	r = searchRequest(handleAlertsConfig, "POST", "/synthetic", "alice", `{"enabled":false}`)
	if r.Code != 200 {
		t.Fatal(r.Body.String())
	}
	info, _ = os.Stat(userAlertFile("alice"))
	if info.Mode().Perm() != 0600 {
		t.Fatalf("saved token file mode %o", info.Mode().Perm())
	}
}

func TestAlertSafetyVerificationCannotOverwriteEdit(t *testing.T) {
	alertFixture(t)
	previous := telegramHTTPClient
	entered, release := make(chan struct{}), make(chan struct{})
	telegramHTTPClient = &http.Client{Timeout: time.Second, Transport: notificationTransport(func(r *http.Request) (*http.Response, error) {
		close(entered)
		<-release
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(`{"ok":true}`)), Header: make(http.Header)}, nil
	})}
	defer func() { telegramHTTPClient = previous }()
	result := make(chan *httptest.ResponseRecorder, 1)
	go func() { result <- searchRequest(handleTestTelegram, "POST", "/synthetic", "alice", "") }()
	<-entered
	edited := searchRequest(handleAlertsConfig, "POST", "/synthetic", "alice", `{"bot_token":"synthetic-B","chat_id":"synthetic-B","enabled":false}`)
	close(release)
	if edited.Code != 200 {
		t.Fatal(edited.Body.String())
	}
	select {
	case r := <-result:
		if r.Code != http.StatusConflict {
			t.Errorf("stale verification status=%d %s", r.Code, r.Body.String())
		}
	case <-time.After(3 * time.Second):
		t.Fatal("verification stuck")
	}
	current := loadUserAlerts("alice")
	if current.Telegram.BotToken != "synthetic-B" || current.Telegram.Verified || current.Telegram.Enabled {
		t.Fatal("verification restored old destination or verified/enabled edited settings")
	}
}

func TestAlertSafetyScanSnapshotCannotUndoMutation(t *testing.T) {
	for _, operation := range []string{"edit", "delete", "reorder"} {
		t.Run(operation, func(t *testing.T) {
			captured := alertFixture(t)
			exe, _ := os.Executable()
			t.Setenv("SALARYSLEUTH_BIN", exe)
			t.Setenv("PHASE1_FAKE_SCRAPER", "held-empty")
			ready, release := filepath.Join(config.DataDir, "scan-ready"), filepath.Join(config.DataDir, "scan-release")
			t.Setenv("ALERT_SCAN_READY", ready)
			t.Setenv("ALERT_SCAN_RELEASE", release)
			done := make(chan struct{})
			go func() { executeScheduledScan("alice", captured, 0); close(done) }()
			t.Cleanup(func() {
				os.WriteFile(release, []byte("release"), 0600)
				select {
				case <-done:
				case <-time.After(6 * time.Second):
					t.Error("scan stuck")
				}
			})
			deadline := time.Now().Add(3 * time.Second)
			for {
				if _, err := os.Stat(ready + ".lever"); err == nil {
					break
				}
				if time.Now().After(deadline) {
					t.Fatal("scan did not enter fake source")
				}
				time.Sleep(time.Millisecond)
			}
			switch operation {
			case "edit":
				r := searchRequest(handleSchedules, "POST", "/synthetic", "alice", `{"id":"one","name":"Changed","type":"custom","query":"new","hour":9,"enabled":false}`)
				if r.Code != 200 {
					t.Fatal(r.Body.String())
				}
			case "delete":
				r := searchRequest(handleDeleteSchedule, "POST", "/synthetic", "alice", `{"id":"one"}`)
				if r.Code != 200 {
					t.Fatal(r.Body.String())
				}
			case "reorder":
				current := loadUserAlerts("alice")
				current.Schedules[0], current.Schedules[1] = current.Schedules[1], current.Schedules[0]
				if err := saveUserAlerts("alice", current); err != nil {
					t.Fatal(err)
				}
			}
			if err := os.WriteFile(release, []byte("release"), 0600); err != nil {
				t.Fatal(err)
			}
			select {
			case <-done:
			case <-time.After(6 * time.Second):
				t.Fatal("scan stuck")
			}
			got := loadUserAlerts("alice")
			switch operation {
			case "edit":
				if got.Schedules[0].Name != "Changed" || got.Schedules[0].Enabled {
					t.Fatal("completion undid schedule edit")
				}
			case "delete":
				if len(got.Schedules) != 1 || got.Schedules[0].ID != "two" {
					t.Fatal("completion resurrected schedule")
				}
			case "reorder":
				if got.Schedules[0].ID != "two" || got.Schedules[0].LastRun != "" || got.Schedules[1].LastRun == "" {
					b, _ := json.Marshal(got.Schedules)
					t.Fatalf("completion did not target stable ID: %s", b)
				}
			}
		})
	}
}

func TestAlertSafetyVerificationSaveFailureIsNotSuccess(t *testing.T) {
	alertFixture(t)
	previous := telegramHTTPClient
	defer func() { telegramHTTPClient = previous }()
	telegramHTTPClient = &http.Client{Transport: notificationTransport(func(*http.Request) (*http.Response, error) {
		if err := os.Remove(userAlertFile("alice")); err != nil {
			t.Error(err)
		}
		if err := os.Mkdir(userAlertFile("alice"), 0700); err != nil {
			t.Error(err)
		}
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(`{"ok":true}`)), Header: make(http.Header)}, nil
	})}
	r := searchRequest(handleTestTelegram, "POST", "/synthetic", "alice", "")
	if r.Code != 500 || strings.Contains(r.Body.String(), `"success":true`) {
		t.Fatalf("verification save failure falsely succeeded: %d %s", r.Code, r.Body.String())
	}
}

func TestAlertSafetyEditAfterVerificationStaysUnverified(t *testing.T) {
	alertFixture(t)
	previous := telegramHTTPClient
	defer func() { telegramHTTPClient = previous }()
	telegramHTTPClient = &http.Client{Transport: notificationTransport(func(*http.Request) (*http.Response, error) {
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(`{"ok":true}`)), Header: make(http.Header)}, nil
	})}
	r := searchRequest(handleTestTelegram, "POST", "/synthetic", "alice", "")
	if r.Code != 200 {
		t.Fatal(r.Body.String())
	}
	r = searchRequest(handleAlertsConfig, "POST", "/synthetic", "alice", `{"chat_id":"synthetic-B","enabled":false}`)
	if r.Code != 200 {
		t.Fatal(r.Body.String())
	}
	got := loadUserAlerts("alice")
	if got.Telegram.Verified || got.Telegram.Enabled || got.Telegram.ChatID != "synthetic-B" {
		t.Fatal("later edit lost or incorrectly verified")
	}
}

// An edit elsewhere in the settings must not swallow the finished scan's alert;
// an edit that invalidates the schedule or destination still must.
func TestAlertSafetyFinishedScanUsesCurrentSettingsToSend(t *testing.T) {
	cases := []struct {
		name string
		edit func() *httptest.ResponseRecorder
		want int
	}{
		{"unrelated schedule deleted", func() *httptest.ResponseRecorder {
			return searchRequest(handleDeleteSchedule, "POST", "/synthetic", "alice", `{"id":"two"}`)
		}, 1},
		{"scanned schedule disabled", func() *httptest.ResponseRecorder {
			return searchRequest(handleSchedules, "POST", "/synthetic", "alice", `{"id":"one","name":"First","type":"custom","query":"synthetic","enabled":false}`)
		}, 0},
		{"destination changed but untested", func() *httptest.ResponseRecorder {
			return searchRequest(handleAlertsConfig, "POST", "/synthetic", "alice", `{"chat_id":"synthetic-B","enabled":true}`)
		}, 0},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			cfg := alertFixture(t)
			cfg.Schedules[0].NotifyEmpty = true
			if err := saveUserAlerts("alice", cfg); err != nil {
				t.Fatal(err)
			}
			captured := loadUserAlerts("alice")
			oldSender := telegramAlertSender
			defer func() { telegramAlertSender = oldSender }()
			sent := 0
			telegramAlertSender = func(context.Context, string, string, string) error { sent++; return nil }
			exe, _ := os.Executable()
			t.Setenv("SALARYSLEUTH_BIN", exe)
			t.Setenv("PHASE1_FAKE_SCRAPER", "held-empty")
			ready, release := filepath.Join(config.DataDir, "scan-ready"), filepath.Join(config.DataDir, "scan-release")
			t.Setenv("ALERT_SCAN_READY", ready)
			t.Setenv("ALERT_SCAN_RELEASE", release)
			done := make(chan struct{})
			go func() { executeScheduledScan("alice", captured, 0); close(done) }()
			for deadline := time.Now().Add(3 * time.Second); ; time.Sleep(time.Millisecond) {
				if _, err := os.Stat(ready + ".lever"); err == nil {
					break
				}
				if time.Now().After(deadline) {
					t.Error("scan did not enter fake source")
					break
				}
			}
			r := tc.edit()
			os.WriteFile(release, []byte("release"), 0600)
			<-done
			if r.Code != 200 {
				t.Fatal(r.Body.String())
			}
			if sent != tc.want {
				t.Fatalf("sent %d messages, want %d", sent, tc.want)
			}
		})
	}
}

func TestAlertSafetyPageReportsFailedScheduleChanges(t *testing.T) {
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("Node is needed to execute the shipped schedule controls")
	}
	if output, err := exec.Command(node, "testdata/alerts-ui.cjs").CombinedOutput(); err != nil {
		t.Fatalf("schedule controls: %v\n%s", err, output)
	}
}
