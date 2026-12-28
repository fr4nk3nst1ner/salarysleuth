package main

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func waitSearchDone(t *testing.T, run *searchRun) {
	t.Helper()
	select {
	case <-run.done:
	case <-time.After(5 * time.Second):
		t.Fatal("search worker did not finish")
	}
}

func seedWorkflowUsers(t *testing.T) {
	t.Helper()
	users := &UserStoreData{Users: map[string]User{
		"admin": {Username: "admin", Role: "admin", PasswordHash: "synthetic-unused", CreatedAt: time.Unix(1, 0)},
		"alice": {Username: "alice", Role: "user", PasswordHash: "synthetic-unused", CreatedAt: time.Unix(2, 0)},
	}}
	if err := saveUsersUnsafe(users); err != nil {
		t.Fatal(err)
	}
}

func TestPhase2RejectedRegistrationKeepsInvitation(t *testing.T) {
	phase1Data(t)
	seedWorkflowUsers(t)
	tokens := &TokenStoreData{Tokens: map[string]RegistrationToken{"synthetic-invite": {Token: "synthetic-invite", Role: "user", ExpiresAt: time.Now().Add(time.Hour)}}}
	if err := saveTokensUnsafe(tokens); err != nil {
		t.Fatal(err)
	}
	response := searchRequest(handleRegister, "POST", "/api/register", "", `{"token":"synthetic-invite","username":"alice","password":"synthetic-password"}`)
	if response.Code != http.StatusConflict {
		t.Fatalf("duplicate status %d", response.Code)
	}
	if loadTokens().Tokens["synthetic-invite"].Used {
		t.Fatal("rejected registration consumed invitation")
	}
	response = searchRequest(handleRegister, "POST", "/api/register", "", `{"token":"synthetic-invite","username":"newuser","password":"synthetic-password"}`)
	if response.Code != 200 || loadTokens().Tokens["synthetic-invite"].UsedBy != "newuser" {
		t.Fatal("invitation not reusable after rejected registration")
	}
}

func TestPhase2ScheduleEditAtLimit(t *testing.T) {
	phase1Data(t)
	seedWorkflowUsers(t)
	ensureAlertsDir()
	cfg := UserAlertConfig{Telegram: TelegramAlertConfig{Verified: true}}
	for i := 0; i < 10; i++ {
		cfg.Schedules = append(cfg.Schedules, ScheduledScan{ID: fmt.Sprint(i), Name: "Original", Type: "default", Hour: 8, CreatedAt: "retained", LastRun: "retained-run"})
	}
	if err := saveUserAlerts("alice", cfg); err != nil {
		t.Fatal(err)
	}
	response := searchRequest(handleSchedules, "POST", "/api/alerts/schedules", "alice", `{"id":"0","name":"Edited","type":"default","hour":9,"enabled":false}`)
	if response.Code != 200 {
		t.Fatalf("edit at limit rejected: %s", response.Body.String())
	}
	loaded := loadUserAlerts("alice")
	if len(loaded.Schedules) != 10 || loaded.Schedules[0].Name != "Edited" || loaded.Schedules[0].CreatedAt != "retained" || loaded.Schedules[0].LastRun != "retained-run" {
		t.Fatal("edit failed or metadata lost")
	}
	response = searchRequest(handleSchedules, "POST", "/api/alerts/schedules", "alice", `{"name":"Eleventh","type":"default","hour":9}`)
	if response.Code != 400 {
		t.Fatal("new schedule bypassed limit")
	}
}

func TestPhase2ExperiencePrecedence(t *testing.T) {
	cfg := getDefaultConfig()
	cfg.Filters.Levels["executive"] = CategoryConfig{Keywords: []string{"chief", "director"}}
	for i := 0; i < 1000; i++ {
		if got := TagJob(Job{Title: "Senior Security Manager"}, cfg).Tags.Level; got != "management" {
			t.Fatalf("unstable precedence: %s", got)
		}
		if got := TagJob(Job{Title: "Senior Security Director"}, cfg).Tags.Level; got != "executive" {
			t.Fatalf("executive precedence lost: %s", got)
		}
	}
}

type notificationTransport func(*http.Request) (*http.Response, error)

func (f notificationTransport) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestPhase2NotificationHasBoundedDeadline(t *testing.T) {
	previous := http.DefaultTransport
	t.Cleanup(func() { http.DefaultTransport = previous })
	bounded := false
	http.DefaultTransport = notificationTransport(func(r *http.Request) (*http.Response, error) {
		deadline, ok := r.Context().Deadline()
		bounded = ok && time.Until(deadline) <= 30*time.Second
		return nil, errors.New("synthetic offline transport")
	})
	_ = sendTelegramMessageWithCreds("synthetic", "synthetic", "synthetic")
	if !bounded {
		t.Fatal("notification can hold account deletion indefinitely")
	}
}

func TestPhase2DeletedUserStopsAlerts(t *testing.T) {
	phase1Data(t)
	seedWorkflowUsers(t)
	ensureAlertsDir()
	isolatedSearches(t)
	cfg := UserAlertConfig{Telegram: TelegramAlertConfig{Enabled: true, Verified: true, BotToken: "synthetic", ChatID: "synthetic"}, Schedules: []ScheduledScan{{ID: "one", Name: "Synthetic", Type: "default", Enabled: true}}}
	if err := saveUserAlerts("alice", cfg); err != nil {
		t.Fatal(err)
	}
	stale := loadUserAlerts("alice")
	run := startTestRun(t, "alice", "pending deletion")
	session := createSession("alice", "user")
	response := searchRequest(handleAdminUsers, "DELETE", "/api/admin/users", "admin", `{"username":"alice"}`)
	if response.Code != 200 {
		t.Fatalf("delete: %s", response.Body.String())
	}
	if _, err := os.Stat(userAlertFile("alice")); !os.IsNotExist(err) {
		t.Fatal("deleted user's alerts file retained")
	}
	if _, ok := loadAllUserAlerts()["alice"]; ok {
		t.Fatal("deleted user's schedules still active")
	}
	if err := saveUserAlerts("alice", stale); err == nil {
		t.Fatal("stale worker resurrected alerts")
	}
	if getSession(session) != nil {
		t.Fatal("deleted user's session retained")
	}
	if _, ok := searches.snapshot("alice", run.id); ok {
		t.Fatal("deleted user's live search retained")
	}
	// Re-creating the same username must not revive old settings/work.
	store := loadUsers()
	store.Users["alice"] = User{Username: "alice", Role: "user", PasswordHash: "synthetic-unused", CreatedAt: time.Now()}
	if err := saveUsersUnsafe(store); err != nil {
		t.Fatal(err)
	}
	if err := saveUserAlerts("alice", stale); err == nil {
		t.Fatal("old account work crossed account recreation")
	}
}

func TestPhase2DeletionDuringSearchAndRecreation(t *testing.T) {
	phase1Data(t)
	seedWorkflowUsers(t)
	ensureHistoryDir()
	isolatedSearches(t)
	previous := customSearchSource
	release := make(chan struct{})
	customSearchSource = func(_ context.Context, query string, _ int, source string) sourceOutcome {
		<-release // Deliberately late worker ignores cancellation.
		return sourceOutcome{Source: source, Status: "success", Jobs: []Job{{ID: source, Title: query}}}
	}
	response := searchRequest(handleCustomSearch, "POST", "/api/search", "alice", `{"query":"old account"}`)
	if response.Code != 200 {
		close(release)
		customSearchSource = previous
		t.Fatal(response.Body.String())
	}
	searches.mu.Lock()
	old := searches.runs[searches.current["alice"]]
	searches.mu.Unlock()
	t.Cleanup(func() { customSearchSource = previous })
	response = searchRequest(handleAdminUsers, "DELETE", "/api/admin/users", "admin", `{"username":"alice"}`)
	if response.Code != 200 {
		close(release)
		waitSearchDone(t, old)
		t.Fatal(response.Body.String())
	}
	store := loadUsers()
	created := time.Now()
	store.Users["alice"] = User{Username: "alice", Role: "user", PasswordHash: "synthetic-unused", CreatedAt: created}
	if err := saveUsersUnsafe(store); err != nil {
		close(release)
		waitSearchDone(t, old)
		t.Fatal(err)
	}
	newRun := startTestRun(t, "alice", "new account")
	close(release)
	waitSearchDone(t, old)
	if len(getUserHistory("alice")) != 0 {
		t.Fatal("late deleted-account worker persisted history")
	}
	if newRun.ctx.Err() != nil {
		t.Fatal("late old-account worker canceled new account's search")
	}
	if view, ok := searches.snapshot("alice", ""); !ok || view["run_id"] != newRun.id {
		t.Fatal("new account run replaced")
	}
}

func TestPhase2DeletionWaitsForCompletionPersistence(t *testing.T) {
	phase1Data(t)
	seedWorkflowUsers(t)
	ensureHistoryDir()
	isolatedSearches(t)
	previous := customSearchSource
	customSearchSource = func(_ context.Context, query string, _ int, source string) sourceOutcome {
		return sourceOutcome{Source: source, Status: "success", Jobs: []Job{{ID: source, Title: query}}}
	}
	t.Cleanup(func() { customSearchSource = previous })
	historyMu.Lock()
	locked := true
	defer func() {
		if locked {
			historyMu.Unlock()
		}
	}()
	response := searchRequest(handleCustomSearch, "POST", "/api/search", "alice", `{"query":"completion boundary"}`)
	if response.Code != 200 {
		t.Fatal(response.Body.String())
	}
	searches.mu.Lock()
	run := searches.runs[searches.current["alice"]]
	searches.mu.Unlock()
	deadline := time.After(5 * time.Second)
	for {
		view, _ := searches.snapshot("alice", run.id)
		if view["is_searching"] == false {
			break
		}
		select {
		case <-deadline:
			t.Fatal("worker did not reach persistence boundary")
		case <-time.After(time.Millisecond):
		}
	}
	deleted := make(chan int, 1)
	go func() {
		deleted <- searchRequest(handleAdminUsers, "DELETE", "/api/admin/users", "admin", `{"username":"alice"}`).Code
	}()
	select {
	case <-deleted:
		t.Fatal("deletion acknowledged before in-flight persistence completed")
	case <-time.After(20 * time.Millisecond):
	}
	historyMu.Unlock()
	locked = false
	waitSearchDone(t, run)
	select {
	case code := <-deleted:
		if code != 200 {
			t.Fatalf("delete status %d", code)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("deletion stuck")
	}
	before := len(getUserHistory("alice"))
	if before != 1 {
		t.Fatal("completed-before-deletion history lost")
	}
	if _, ok := searches.snapshot("alice", run.id); ok {
		t.Fatal("completed deleted-user run visible")
	}
}

func TestPhase2DeletedUserCannotSendFromStaleSnapshot(t *testing.T) {
	phase1Data(t)
	seedWorkflowUsers(t)
	ensureAlertsDir()
	cfg := UserAlertConfig{Telegram: TelegramAlertConfig{Enabled: true, Verified: true, BotToken: "synthetic", ChatID: "synthetic"}}
	if err := saveUserAlerts("alice", cfg); err != nil {
		t.Fatal(err)
	}
	cfg = loadUserAlerts("alice")
	previous := telegramAlertSender
	entered, release := make(chan struct{}), make(chan struct{})
	calls := 0
	telegramAlertSender = func(_ context.Context, _, _, _ string) error { calls++; close(entered); <-release; return nil }
	t.Cleanup(func() { telegramAlertSender = previous })
	sent := make(chan error, 1)
	go func() { sent <- sendOwnedTelegramNotification("alice", cfg, "synthetic") }()
	<-entered
	deleted := make(chan int, 1)
	go func() {
		deleted <- searchRequest(handleAdminUsers, "DELETE", "/api/admin/users", "admin", `{"username":"alice"}`).Code
	}()
	select {
	case <-deleted:
		close(release)
		t.Fatal("delete acknowledged during issued notification")
	case <-time.After(20 * time.Millisecond):
	}
	close(release)
	if err := <-sent; err != nil {
		t.Fatal(err)
	}
	if code := <-deleted; code != 200 {
		t.Fatalf("delete status %d", code)
	}
	if err := sendOwnedTelegramNotification("alice", cfg, "stale"); err == nil {
		t.Fatal("stale alert sent after deletion")
	}
	if calls != 1 {
		t.Fatal("sender called after deletion")
	}
}

func TestPhase2LegacyFilesStillLoad(t *testing.T) {
	phase1Data(t)
	seedWorkflowUsers(t)
	ensureAlertsDir()
	ensureHistoryDir()
	fixtures := map[string]string{
		filepath.Join(config.DataDir, "jobs.json"): `{"last_updated":"2026-12-28T00:00:00Z","jobs":[{"id":"legacy","company":"Example","title":"Synthetic","location":"Remote","url":"https://example.test","source":"lever"}]}`,
		userSavedJobsFile("alice"):                 `{"username":"alice","jobs":[{"job_id":"legacy","company":"Example","title":"Synthetic","location":"Remote","url":"https://example.test","source":"lever","saved_at":"2026-12-28T00:00:00Z"}]}`,
		userAlertFile("alice"):                     `{"telegram":{"enabled":false,"bot_token":"","chat_id":"","verified":true},"schedules":[{"id":"legacy","name":"Legacy","type":"custom","query":"synthetic","schedule":"daily","hour":8,"minute":0,"enabled":true}]}`,
		userHistoryFile("alice"):                   `{"username":"alice","entries":[{"id":"legacy","timestamp":"2026-12-28T00:00:00Z","type":"custom_search","query":"synthetic","result_count":1,"results_file":"legacy.json"}]}`,
	}
	ensureSavedJobsDir()
	for path, data := range fixtures {
		if err := os.WriteFile(path, []byte(data), 0600); err != nil {
			t.Fatal(err)
		}
	}
	if authenticationMode() != "login" || len(loadUserAlerts("alice").Schedules) != 1 || len(loadUserHistory("alice").Entries) != 1 {
		t.Fatal("legacy user/alert/history format failed")
	}
	if len(loadJobStore().Jobs) != 1 {
		t.Fatal("legacy job format failed")
	}
	if len(getUserSavedJobsList("alice")) != 1 {
		t.Fatal("legacy saved jobs failed")
	}
}
