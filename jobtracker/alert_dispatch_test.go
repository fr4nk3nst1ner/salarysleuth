package main

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestAlertSafetyEditCancelsSendPausedBeforeHTTP(t *testing.T) {
	cfg := alertFixture(t)
	oldSender, oldHTTP := telegramAlertSender, telegramHTTPClient
	defer func() { telegramAlertSender = oldSender; telegramHTTPClient = oldHTTP }()
	entered, release := make(chan struct{}), make(chan struct{})
	calls := 0
	telegramHTTPClient = &http.Client{Transport: notificationTransport(func(*http.Request) (*http.Response, error) {
		calls++
		return nil, errors.New("must not issue stale request")
	})}
	telegramAlertSender = func(ctx context.Context, bot, chat, text string) error {
		close(entered)
		<-release
		return sendTelegramMessageWithContext(ctx, bot, chat, text)
	}
	done := make(chan error, 1)
	go func() { done <- sendOwnedTelegramNotification("alice", cfg, "synthetic") }()
	<-entered
	r := searchRequest(handleAlertsConfig, "POST", "/synthetic", "alice", `{"enabled":false}`)
	close(release)
	if r.Code != 200 {
		t.Fatal(r.Body.String())
	}
	if err := <-done; err == nil || calls != 0 {
		t.Fatalf("stale admitted send issued after edit: err=%v calls=%d", err, calls)
	}
}

func TestAlertSafetySlowHTTPDoesNotBlockEditOrFallback(t *testing.T) {
	cfg := alertFixture(t)
	oldHTTP := telegramHTTPClient
	defer func() { telegramHTTPClient = oldHTTP }()
	entered, release := make(chan struct{}), make(chan struct{})
	calls := 0
	telegramHTTPClient = &http.Client{Timeout: time.Second, Transport: notificationTransport(func(r *http.Request) (*http.Response, error) {
		calls++
		if calls == 1 {
			close(entered)
			<-release
		}
		return &http.Response{StatusCode: 400, Body: io.NopCloser(strings.NewReader(`{"ok":false}`)), Header: make(http.Header)}, nil
	})}
	sent := make(chan error, 1)
	go func() { sent <- sendOwnedTelegramNotification("alice", cfg, "synthetic") }()
	<-entered
	edited := make(chan int, 1)
	go func() {
		edited <- searchRequest(handleAlertsConfig, "POST", "/synthetic", "alice", `{"chat_id":"synthetic-B","enabled":true}`).Code
	}()
	select {
	case code := <-edited:
		if code != 200 {
			t.Errorf("edit failed: %d", code)
		}
	case <-time.After(time.Second):
		close(release)
		<-sent
		t.Fatal("slow HTTP blocked edit")
	}
	close(release)
	if err := <-sent; err == nil {
		t.Fatal("expected stale/canceled send failure")
	}
	if calls != 1 {
		t.Fatalf("stale fallback issued: %d requests", calls)
	}
}

func TestAlertSafetyCatalogBatchesStopAfterAcknowledgedEdit(t *testing.T) {
	alertFixture(t)
	oldSender := telegramAlertSender
	defer func() { telegramAlertSender = oldSender }()
	calls := 0
	telegramAlertSender = func(_ context.Context, _, _, _ string) error {
		calls++
		r := searchRequest(handleAlertsConfig, "POST", "/synthetic", "alice", `{"enabled":false}`)
		if r.Code != 200 {
			t.Error(r.Body.String())
		}
		return nil
	}
	jobs := make([]Job, 11)
	for i := range jobs {
		jobs[i] = Job{Title: "Synthetic", Company: "Example", URL: "https://example.test"}
	}
	notifySubscribedUsers("Synthetic", jobs)
	if calls != 1 {
		t.Fatalf("sent another catalog batch after disable: %d", calls)
	}
}

func TestAlertSafetyFailedAtomicSaveKeepsOriginalAndReportsFailure(t *testing.T) {
	alertFixture(t)
	before, err := os.ReadFile(userAlertFile("alice"))
	if err != nil {
		t.Fatal(err)
	}
	oldRename, oldHTTP := alertRename, telegramHTTPClient
	defer func() { alertRename = oldRename; telegramHTTPClient = oldHTTP }()
	alertRename = func(string, string) error { return errors.New("synthetic rename failure") }
	telegramHTTPClient = &http.Client{Transport: notificationTransport(func(*http.Request) (*http.Response, error) {
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(`{"ok":true}`)), Header: make(http.Header)}, nil
	})}
	for _, handler := range []http.HandlerFunc{handleAlertsConfig, handleSchedules, handleDeleteSchedule, handleTestTelegram} {
		r := searchRequest(handler, "POST", "/synthetic", "alice", `{"id":"one","name":"Changed","type":"custom","query":"synthetic","hour":9}`)
		if r.Code != 500 {
			t.Errorf("failed atomic save reported %d: %s", r.Code, r.Body.String())
		}
		got, _ := os.ReadFile(userAlertFile("alice"))
		if string(got) != string(before) {
			t.Fatal("failed save changed original")
		}
		leftovers, _ := filepath.Glob(filepath.Join(alertsDir(), ".alerts-*"))
		if len(leftovers) > 0 {
			t.Fatal("temporary secret file retained")
		}
	}
}

func TestAlertSafetyOldFormatAndOldReaderCompatibility(t *testing.T) {
	alertFixture(t)
	raw := `{"telegram":{"enabled":true,"verified":true,"bot_token":"synthetic","chat_id":"synthetic"},"schedules":[{"id":"one","name":"Legacy","type":"custom","query":"synthetic","enabled":true}]}`
	if err := os.WriteFile(userAlertFile("alice"), []byte(raw), 0644); err != nil {
		t.Fatal(err)
	}
	r := searchRequest(handleSchedules, "POST", "/synthetic", "alice", `{"id":"one","name":"Edited","type":"custom","query":"synthetic","enabled":true}`)
	if r.Code != 200 {
		t.Fatal(r.Body.String())
	}
	data, err := os.ReadFile(userAlertFile("alice"))
	if err != nil {
		t.Fatal(err)
	}
	// The old reader's exact fields ignore additive revision fields.
	var legacy struct {
		Telegram  TelegramAlertConfig `json:"telegram"`
		Schedules []struct {
			ID   string `json:"id"`
			Name string `json:"name"`
		} `json:"schedules"`
	}
	if err := json.Unmarshal(data, &legacy); err != nil || legacy.Telegram.BotToken != "synthetic" || len(legacy.Schedules) != 1 || legacy.Schedules[0].Name != "Edited" {
		t.Fatalf("old-format compatibility: %v", err)
	}
}

func TestAlertSafetyConcurrentHandlersKeepIndependentChanges(t *testing.T) {
	for i := 0; i < 30; i++ {
		alertFixture(t)
		start := make(chan struct{})
		var wg sync.WaitGroup
		wg.Add(2)
		go func() {
			defer wg.Done()
			<-start
			r := searchRequest(handleAlertsConfig, "POST", "/synthetic", "alice", `{"chat_id":"synthetic-B","enabled":false}`)
			if r.Code != 200 {
				t.Error(r.Body.String())
			}
		}()
		go func() {
			defer wg.Done()
			<-start
			r := searchRequest(handleDeleteSchedule, "POST", "/synthetic", "alice", `{"id":"two"}`)
			if r.Code != 200 {
				t.Error(r.Body.String())
			}
		}()
		close(start)
		wg.Wait()
		cfg := loadUserAlerts("alice")
		if cfg.Telegram.ChatID != "synthetic-B" || len(cfg.Schedules) != 1 || cfg.Schedules[0].ID != "one" {
			t.Fatal("concurrent handler lost another mutation")
		}
	}
}

func TestAlertSafetyOnlyRelevantSavedEditsStopRemainingBatches(t *testing.T) {
	deleteSchedule := func(id string) func() int {
		return func() int {
			return searchRequest(handleDeleteSchedule, "POST", "/synthetic", "alice", `{"id":"`+id+`"}`).Code
		}
	}
	cases := []struct {
		name string
		edit func() int
		code int
		want int
	}{
		{"unrelated schedule deleted", deleteSchedule("two"), 200, 3},
		{"own schedule deleted", deleteSchedule("one"), 200, 1},
		{"failed save", func() int {
			old := alertRename
			defer func() { alertRename = old }()
			alertRename = func(string, string) error { return errors.New("synthetic rename failure") }
			return searchRequest(handleAlertsConfig, "POST", "/synthetic", "alice", `{"enabled":false}`).Code
		}, 500, 3},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			cfg := alertFixture(t)
			cfg.sendScheduleID = "one"
			oldSender := telegramAlertSender
			defer func() { telegramAlertSender = oldSender }()
			calls := 0
			telegramAlertSender = func(ctx context.Context, _, _, _ string) error {
				calls++
				if calls == 1 {
					if code := tc.edit(); code != tc.code {
						t.Errorf("edit returned %d, want %d", code, tc.code)
					}
					if stopped := ctx.Err() != nil; stopped != (tc.want == 1) {
						t.Errorf("in-progress send canceled = %v", stopped)
					}
				}
				return nil
			}
			jobs := make([]Job, 21)
			for i := range jobs {
				jobs[i] = Job{Title: "Synthetic", Company: "Example", URL: "https://example.test"}
			}
			sendOwnedTelegramJobAlert("alice", cfg, "Synthetic", jobs)
			if calls != tc.want {
				t.Fatalf("sent %d batches, want %d", calls, tc.want)
			}
		})
	}
}

func TestAlertSafetyScheduleEditDuringTelegramTestStillVerifies(t *testing.T) {
	alertFixture(t)
	if r := searchRequest(handleAlertsConfig, "POST", "/synthetic", "alice", `{"enabled":false}`); r.Code != 200 {
		t.Fatal(r.Body.String())
	}
	oldSender := telegramAlertSender
	defer func() { telegramAlertSender = oldSender }()
	telegramAlertSender = func(context.Context, string, string, string) error {
		if r := searchRequest(handleDeleteSchedule, "POST", "/synthetic", "alice", `{"id":"two"}`); r.Code != 200 {
			t.Error(r.Body.String())
		}
		return nil
	}
	if r := searchRequest(handleTestTelegram, "POST", "/synthetic", "alice", ""); r.Code != 200 {
		t.Fatalf("unrelated edit failed the test: %d %s", r.Code, r.Body.String())
	}
	if got := loadUserAlerts("alice"); !got.Telegram.Verified || len(got.Schedules) != 1 {
		t.Fatal("verification or schedule edit lost")
	}
}
