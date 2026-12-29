package main

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func isolatedSearches(t *testing.T) {
	t.Helper()
	previous := searches
	searches = newSearchRegistry()
	t.Cleanup(func() { searches = previous })
}
func searchRequest(handler http.HandlerFunc, method, path, owner, body string) *httptest.ResponseRecorder {
	r := httptest.NewRequest(method, path, strings.NewReader(body))
	r.Header.Set("X-Auth-User", owner)
	userStoreMu.RLock()
	identity, _ := accountIdentityUnsafe(owner)
	userStoreMu.RUnlock()
	r = withRequestAccount(r, User{Username: owner, CreatedAt: identity})
	w := httptest.NewRecorder()
	handler(w, r)
	return w
}
func startTestRun(t *testing.T, owner, query string) *searchRun {
	t.Helper()
	run, err := searches.start(owner, query)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(run.cancel)
	return run
}
func TestPhase2ForeignUserCannotReadSearch(t *testing.T) {
	phase1Data(t)
	if err := saveUsersUnsafe(&UserStoreData{Users: map[string]User{"bob": {Username: "bob", Role: "user", PasswordHash: "synthetic-unused"}}}); err != nil {
		t.Fatal(err)
	}
	isolatedSearches(t)
	run := startTestRun(t, "alice", "alice-private-query")
	for _, suffix := range []string{"", "?run_id=" + run.id} {
		response := searchRequest(handleSearchStatus, "GET", "/api/search/status"+suffix, "bob", "")
		if strings.Contains(response.Body.String(), "alice-private-query") {
			t.Fatal("Bob can read Alice's private query")
		}
		if suffix != "" && response.Code != http.StatusNotFound {
			t.Fatalf("foreign ID: %d", response.Code)
		}
	}
	response := searchRequest(handleCancelSearch, "POST", "/api/search/cancel", "bob", `{"run_id":"`+run.id+`"}`)
	if response.Code != http.StatusNotFound || run.ctx.Err() != nil {
		t.Fatal("foreign cancellation affected Alice")
	}
	response = searchRequest(handleSearchStatus, "GET", "/api/search/status", "", "")
	if response.Code != http.StatusUnauthorized {
		t.Fatal("missing owner accepted")
	}
}
func TestPhase2ReplacementAndStaleWorkers(t *testing.T) {
	isolatedSearches(t)
	old := startTestRun(t, "alice", "old query")
	bob := startTestRun(t, "bob", "bob query")
	newRun := startTestRun(t, "alice", "new query")
	if old.ctx.Err() != context.Canceled || bob.ctx.Err() != nil {
		t.Fatal("replacement must cancel only owner's old run")
	}
	searches.addSource(old.id, sourceOutcome{Source: "lever", Status: "success"}, []TaggedJob{{Job: Job{ID: "old"}}})
	searches.finish(old.id)
	searches.addSource(newRun.id, sourceOutcome{Source: "lever", Status: "success"}, []TaggedJob{{Job: Job{ID: "new"}}})
	view, _ := searches.snapshot("alice", "")
	if view["run_id"] != newRun.id || view["query"] != "new query" || len(view["results"].([]TaggedJob)) != 1 || view["results"].([]TaggedJob)[0].Job.ID != "new" {
		t.Fatalf("old worker changed newer run: %+v", view)
	}
	if response := searchRequest(handleCancelSearch, "POST", "/api/search/cancel", "alice", `{}`); response.Code != http.StatusBadRequest {
		t.Fatal("cancel must name its run")
	}
}
func TestPhase2SearchCapacity(t *testing.T) {
	isolatedSearches(t)
	first := startTestRun(t, "alice", "first")
	second := startTestRun(t, "alice", "second")
	if _, err := searches.start("alice", "third"); err == nil {
		t.Fatal("canceled cleanup must count against user limit")
	}
	if second.ctx.Err() != nil {
		t.Fatal("rejected start canceled current run")
	}
	bob := startTestRun(t, "bob", "bob query")
	startTestRun(t, "dave", "dave query")
	if _, err := searches.start("charlie", "fifth"); err == nil {
		t.Fatal("global worker limit bypassed")
	}
	searches.finish(first.id)
	charlie := startTestRun(t, "charlie", "after cleanup")
	if bob.ctx.Err() != nil || charlie.ctx.Err() != nil {
		t.Fatal("other owners affected")
	}
}
func TestPhase2SearchRetentionAndRevocation(t *testing.T) {
	isolatedSearches(t)
	active := startTestRun(t, "alice", "active")
	for i := 0; i < maxRetainedSearches+10; i++ {
		run := startTestRun(t, "bob", "finished")
		searches.finish(run.id)
	}
	if len(searches.runs) > maxRetainedSearches {
		t.Fatal("retained runs unbounded")
	}
	if _, ok := searches.snapshot("alice", active.id); !ok {
		t.Fatal("active run evicted")
	}
	searches.revokeOwner("alice")
	if _, ok := searches.snapshot("alice", active.id); ok || active.ctx.Err() != context.Canceled {
		t.Fatal("revocation left run visible/running")
	}
	searches.finish(active.id)
	if _, exists := searches.runs[active.id]; exists {
		t.Fatal("revoked run retained after worker finished")
	}
	run := startTestRun(t, "bob", "expired")
	searches.finish(run.id)
	run.finished = time.Now().Add(-searchRetention - time.Second)
	if _, ok := searches.snapshot("bob", run.id); ok {
		t.Fatal("expired run retained")
	}
}
func TestPhase2TwoUserSearchJourney(t *testing.T) {
	phase1Data(t)
	ensureHistoryDir()
	isolatedSearches(t)
	previous := customSearchSource
	release := make(chan struct{})
	customSearchSource = func(ctx context.Context, query string, pages int, source string) sourceOutcome {
		select {
		case <-ctx.Done():
			return sourceOutcome{Source: source, Status: "canceled"}
		case <-release:
			return sourceOutcome{Source: source, Status: "success", Jobs: []Job{{ID: query + "-" + source, Title: query}}}
		}
	}
	var started []*searchRun
	t.Cleanup(func() {
		for _, run := range started {
			run.cancel()
		}
		for _, run := range started {
			select {
			case <-run.done:
			case <-time.After(5 * time.Second):
				t.Error("worker failed to stop")
			}
		}
		customSearchSource = previous
	})
	users := &UserStoreData{Users: map[string]User{"alice": {Username: "alice", Role: "user", PasswordHash: "synthetic-unused"}, "bob": {Username: "bob", Role: "user", PasswordHash: "synthetic-unused"}}}
	if err := saveUsersUnsafe(users); err != nil {
		t.Fatal(err)
	}
	mux := http.NewServeMux()
	mux.HandleFunc("/api/search", requireAuth(handleCustomSearch))
	mux.HandleFunc("/api/search/status", requireAuth(handleSearchStatus))
	mux.HandleFunc("/api/search/cancel", requireAuth(handleCancelSearch))
	server := httptest.NewServer(mux)
	defer server.Close()
	call := func(owner, method, path, body string) (int, map[string]interface{}) {
		t.Helper()
		req, _ := http.NewRequest(method, server.URL+path, strings.NewReader(body))
		req.AddCookie(&http.Cookie{Name: "session", Value: createSession(owner, "user")})
		req.Header.Set("X-Auth-User", "alice")
		resp, err := server.Client().Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		var data map[string]interface{}
		if err = json.NewDecoder(resp.Body).Decode(&data); err != nil {
			t.Fatal(err)
		}
		return resp.StatusCode, data
	}
	ids := map[string]string{}
	for _, owner := range []string{"alice", "bob"} {
		code, data := call(owner, "POST", "/api/search", `{"query":"`+owner+` private"}`)
		if code != 200 {
			t.Fatalf("start %s: %d %+v", owner, code, data)
		}
		ids[owner] = data["run_id"].(string)
		searches.mu.Lock()
		started = append(started, searches.runs[ids[owner]])
		searches.mu.Unlock()
	}
	if ids["alice"] == ids["bob"] {
		t.Fatal("run IDs collide")
	}
	code, _ := call("bob", "GET", "/api/search/status?run_id="+ids["alice"], "")
	if code != 404 {
		t.Fatal("foreign run readable over HTTP")
	}
	code, _ = call("bob", "POST", "/api/search/cancel", `{"run_id":"`+ids["alice"]+`"}`)
	if code != 404 {
		t.Fatal("foreign run canceled over HTTP")
	}
	_, view := call("bob", "GET", "/api/search/status", "")
	if view["query"] != "bob private" || view["is_searching"] != true {
		t.Fatalf("Bob's run replaced: %+v", view)
	}
	call("alice", "POST", "/api/search/cancel", `{"run_id":"`+ids["alice"]+`"}`)
	close(release)
	for _, run := range started {
		select {
		case <-run.done:
		case <-time.After(5 * time.Second):
			t.Fatal("worker timeout")
		}
	}
	_, view = call("bob", "GET", "/api/search/status?run_id="+ids["bob"], "")
	if view["status"] != "success" || view["count"] != float64(len(scanSources)) {
		t.Fatalf("Bob's results lost: %+v", view)
	}
	if len(getUserHistory("alice")) != 0 || len(getUserHistory("bob")) != 1 {
		t.Fatal("history ownership/canceled handling wrong")
	}
}
