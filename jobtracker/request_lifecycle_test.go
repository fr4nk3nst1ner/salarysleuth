package main

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"
)

type pausedAccountRequestBody struct {
	io.Reader
	entered, release chan struct{}
	once             sync.Once
}

func (b *pausedAccountRequestBody) Read(p []byte) (int, error) {
	b.once.Do(func() { close(b.entered); <-b.release })
	return b.Reader.Read(p)
}
func (b *pausedAccountRequestBody) Close() error { return nil }

// A slow request body pauses after real middleware authentication, but before
// the handler has read/bound alert settings to an account generation.
func TestPhase2OldAuthenticatedRequestCannotWriteRecreatedAccount(t *testing.T) {
	for _, test := range []struct {
		name, path, body string
		handler          http.HandlerFunc
	}{
		{"alerts", "/api/alerts/config", `{"bot_token":"old-account-synthetic","chat_id":"old-account-chat","enabled":true}`, handleAlertsConfig},
		{"search", "/api/search/custom", `{"query":"old-account-query"}`, handleCustomSearch},
		{"schedules", "/api/alerts/schedules", `{"name":"old schedule","type":"custom","query":"synthetic","hour":9}`, handleSchedules},
		{"saved job", "/api/saved", `{"job_id":"old-job"}`, handleSavedJobs},
		{"history", "/api/history", `{"type":"filter","query":"old query"}`, handleHistory},
	} {
		t.Run(test.name, func(t *testing.T) { testOldRequestAfterRecreation(t, test.path, test.body, test.handler) })
	}
}

func testOldRequestAfterRecreation(t *testing.T, path, payload string, handler http.HandlerFunc) {
	t.Helper()
	phase1Data(t)
	seedWorkflowUsers(t)
	ensureAlertsDir()
	isolatedSearches(t)
	token := createSession("alice", "user")
	body := &pausedAccountRequestBody{
		Reader:  strings.NewReader(payload),
		entered: make(chan struct{}), release: make(chan struct{}),
	}
	request := httptest.NewRequest("POST", path, body)
	request.AddCookie(&http.Cookie{Name: sessionCookieName, Value: token})
	response := httptest.NewRecorder()
	done := make(chan struct{})
	go func() { requireAuth(handler)(response, request); close(done) }()
	select {
	case <-body.entered:
	case <-time.After(5 * time.Second):
		t.Fatal("handler did not reach body decode")
	}
	defer func() {
		select {
		case <-body.release:
		default:
			close(body.release)
		}
		select {
		case <-done:
		case <-time.After(5 * time.Second):
			t.Error("request did not finish")
		}
	}()
	deleted := searchRequest(handleAdminUsers, "DELETE", "/api/admin/users", "admin", `{"username":"alice"}`)
	if deleted.Code != http.StatusOK {
		t.Fatal(deleted.Body.String())
	}
	if getSession(token) != nil {
		t.Fatal("fixture expected old session invalidated")
	}
	userStoreMu.Lock()
	store := loadUsersUnsafe()
	store.Users["alice"] = User{Username: "alice", Role: "user", PasswordHash: "synthetic-new-account", CreatedAt: time.Unix(500, 0)}
	err := saveUsersUnsafe(store)
	userStoreMu.Unlock()
	if err != nil {
		t.Fatal(err)
	}
	close(body.release)
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("request timeout")
	}
	if response.Code != http.StatusUnauthorized {
		t.Fatalf("old request was not rejected: %d %s", response.Code, response.Body.String())
	}
	if len(getUserSavedJobsList("alice")) != 0 || len(getUserHistory("alice")) != 0 {
		t.Fatal("old request wrote saved jobs or history")
	}
	current := loadUserAlerts("alice")
	if current.Telegram.BotToken == "old-account-synthetic" || current.Telegram.ChatID == "old-account-chat" {
		t.Fatalf("request authenticated as deleted account wrote recreated account: status=%d body=%s", response.Code, response.Body.String())
	}
}
