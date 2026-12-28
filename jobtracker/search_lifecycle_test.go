package main

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"
)

type pausedCancelRequestBody struct {
	io.Reader
	entered, release chan struct{}
	once             sync.Once
}

func (b *pausedCancelRequestBody) Read(p []byte) (int, error) {
	b.once.Do(func() { close(b.entered); <-b.release })
	return b.Reader.Read(p)
}
func (b *pausedCancelRequestBody) Close() error { return nil }

func TestPhase2OldAccountCannotCancelRecreatedAccountRun(t *testing.T) {
	phase1Data(t)
	seedWorkflowUsers(t)
	isolatedSearches(t)
	token := createSession("alice", "user")
	body := &pausedCancelRequestBody{Reader: strings.NewReader(""), entered: make(chan struct{}), release: make(chan struct{})}
	req := httptest.NewRequest("POST", "/api/search/cancel", body)
	req.AddCookie(&http.Cookie{Name: sessionCookieName, Value: token})
	w := httptest.NewRecorder()
	done := make(chan struct{})
	go func() { requireAuth(handleCancelSearch)(w, req); close(done) }()
	select {
	case <-body.entered:
	case <-time.After(5 * time.Second):
		t.Fatal("cancel did not reach decode")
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
			t.Error("cancel did not finish")
		}
	}()
	deleted := searchRequest(handleAdminUsers, "DELETE", "/api/admin/users", "admin", `{"username":"alice"}`)
	if deleted.Code != http.StatusOK {
		t.Fatal(deleted.Body.String())
	}
	if getSession(token) != nil {
		t.Fatal("old session retained")
	}
	userStoreMu.Lock()
	store := loadUsersUnsafe()
	created := time.Unix(500, 0)
	store.Users["alice"] = User{Username: "alice", Role: "user", PasswordHash: "synthetic-new-account", CreatedAt: created}
	err := saveUsersUnsafe(store)
	userStoreMu.Unlock()
	if err != nil {
		t.Fatal(err)
	}
	run := startTestRun(t, "alice", "new account private query")
	run.accountCreatedAt = created
	body.Reader = strings.NewReader(fmt.Sprintf(`{"run_id":%q}`, run.id))
	close(body.release)
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("cancel timeout")
	}
	if w.Code != http.StatusUnauthorized || run.ctx.Err() == context.Canceled {
		t.Fatalf("old authenticated cancellation crossed recreation: status=%d canceled=%v body=%s", w.Code, run.ctx.Err(), w.Body.String())
	}
}

func TestPhase2OldAccountCannotReadRecreatedAccountRun(t *testing.T) {
	phase1Data(t)
	seedWorkflowUsers(t)
	isolatedSearches(t)
	token := createSession("alice", "user")
	req := httptest.NewRequest("GET", "/api/search/status", nil)
	req.AddCookie(&http.Cookie{Name: sessionCookieName, Value: token})
	var authenticated *http.Request
	// Capture the real middleware output, modeling a scheduling pause before
	// the downstream handler executes. No caller-controlled identity is injected.
	requireAuth(func(w http.ResponseWriter, r *http.Request) { authenticated = r })(httptest.NewRecorder(), req)
	if authenticated == nil {
		t.Fatal("authentication did not complete")
	}
	deleted := searchRequest(handleAdminUsers, "DELETE", "/api/admin/users", "admin", `{"username":"alice"}`)
	if deleted.Code != http.StatusOK {
		t.Fatal(deleted.Body.String())
	}
	userStoreMu.Lock()
	store := loadUsersUnsafe()
	created := time.Unix(500, 0)
	store.Users["alice"] = User{Username: "alice", Role: "user", PasswordHash: "synthetic-new-account", CreatedAt: created}
	err := saveUsersUnsafe(store)
	userStoreMu.Unlock()
	if err != nil {
		t.Fatal(err)
	}
	run := startTestRun(t, "alice", "new account private query")
	run.accountCreatedAt = created
	w := httptest.NewRecorder()
	handleSearchStatus(w, authenticated)
	if w.Code != http.StatusUnauthorized || strings.Contains(w.Body.String(), "new account private query") {
		t.Fatalf("old authenticated status crossed recreation: status=%d body=%s", w.Code, w.Body.String())
	}
}
