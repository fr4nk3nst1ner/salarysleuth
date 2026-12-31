package main

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"testing"
	"time"
)

// Neither another website nor another site on this domain may act for a visitor.
func TestOtherSitesCannotAct(t *testing.T) {
	publicFixture(t)
	freshLoginLimit(t)
	hash, _ := hashPassword("right password")
	writeUsers(t, User{Username: "owner", PasswordHash: hash, Role: "admin", CreatedAt: time.Now()})
	cookie := &http.Cookie{Name: sessionCookieName, Value: createSession("owner", "admin")}
	ran := func(http.ResponseWriter, *http.Request) {}
	call := func(handler http.HandlerFunc, method, from string) int {
		r := httptest.NewRequest(method, "/", nil)
		r.AddCookie(cookie)
		if from != "" {
			r.Header.Set("Sec-Fetch-Site", from)
		}
		w := httptest.NewRecorder()
		handler(w, r)
		return w.Code
	}
	for name, handler := range map[string]http.HandlerFunc{"account": requireAuth(ran), "admin": requireAdmin(ran), "invited": requireInvited(ran), "search": allowGuest(ran)} {
		for from, want := range map[string]int{"": 200, "same-origin": 200, "none": 200, "same-site": 403, "cross-site": 403} {
			for _, method := range []string{"POST", "PUT", "DELETE"} {
				if got := call(handler, method, from); got != want {
					t.Errorf("%s %s from %q: %d, want %d", name, method, from, got, want)
				}
			}
			if got := call(handler, "GET", from); got != 200 {
				t.Errorf("%s: reading from %q: %d", name, from, got)
			}
		}
	}
	for from, want := range map[string]int{"cross-site": 403, "same-site": 403, "same-origin": 200} {
		if got := postLogin("owner", "right password", "192.0.2.1", map[string]string{"Sec-Fetch-Site": from}).Code; got != want {
			t.Errorf("sign-in from %s: %d, want %d", from, got, want)
		}
	}
}

func TestCorrectSignInsAreLimited(t *testing.T) {
	publicFixture(t)
	freshLoginLimit(t)
	hash, _ := hashPassword("right password")
	writeUsers(t, User{Username: "owner", PasswordHash: hash, Role: "admin", CreatedAt: time.Now()},
		User{Username: "other", PasswordHash: hash, Role: "user", CreatedAt: time.Now()})
	first := createSession("owner", "admin")
	mine := createSession("other", "user")
	for range 12 {
		createSession("owner", "admin")
	}
	held := 0
	sessionMu.RLock()
	for _, session := range sessions {
		if session.Username == "owner" {
			held++
		}
	}
	sessionMu.RUnlock()
	if held != maxSessions || getSession(first) != nil || getSession(mine) == nil {
		t.Errorf("%d sessions; oldest kept: %t; another account's kept: %t", held, getSession(first) != nil, getSession(mine) != nil)
	}
	for range 29 {
		publicUsage.take(time.Now(), []usageRule{{"sign-in:owner", 30, time.Hour}})
	}
	for i, want := range []int{200, 429} { // The 30th and the 31st.
		if code := postLogin("owner", "right password", "192.0.2.9", nil).Code; code != want {
			t.Errorf("sign-in %d: %d, want %d", 30+i, code, want)
		}
	}
	if code := postLogin("other", "wrong password", "192.0.2.9", nil).Code; code != 401 {
		t.Errorf("wrong password: %d", code)
	}
	if code := postLogin("other", "right password", "192.0.2.9", nil).Code; code != 200 {
		t.Errorf("another account: %d", code)
	}
}

// An invitation must not open what a deleted account left, or imitate a name.
func TestInvitedNamesAreFree(t *testing.T) {
	publicFixture(t)
	ensureSavedJobsDir()
	os.WriteFile(userSavedJobsFile("gone"), []byte(`{"jobs":[]}`), 0600)
	invitation := RegistrationToken{Token: "invite", Role: "user", CreatedBy: "owner", CreatedAt: time.Now(), ExpiresAt: time.Now().Add(time.Hour)}
	if err := saveTokensUnsafe(&TokenStoreData{Tokens: map[string]RegistrationToken{"invite": invitation}}); err != nil {
		t.Fatal(err)
	}
	for name, want := range map[string]int{"gone": 409, "OWNER": 409, "owner": 409} {
		_, message, status := saveInvitedUser(User{Username: name, PasswordHash: "x", CreatedAt: time.Now()}, "invite")
		if status != want {
			t.Errorf("%s: %d %s", name, status, message)
		}
	}
	if _, message, _ := saveInvitedUser(User{Username: "newcomer", PasswordHash: "x", CreatedAt: time.Now()}, "invite"); message != "" {
		t.Errorf("a refused name used up the invitation, or a free one was refused: %s", message)
	}
}

// Making a list takes much memory, so visitors must share one.
func TestListsAreMadeOnce(t *testing.T) {
	publicFixture(t)
	jobs := []Job{{ID: "1", Title: "Software Engineer", Company: "Acme", Source: "lever", URL: "https://example.test/1"}}
	list := readyLists[0]
	if err := list.save(JobStore{Jobs: jobs}); err != nil {
		t.Fatal(err)
	}
	saveJobs(t, jobs...)
	r := httptest.NewRequest("GET", "/", nil)
	cfg := getDefaultConfig()
	first := must(list.reply(r, cfg))
	var group sync.WaitGroup
	for range 20 {
		group.Go(func() {
			if again := must(list.reply(r, cfg)); &again[0] != &first[0] {
				t.Error("the list was made again though nothing changed")
			}
		})
	}
	group.Wait()
	if err := list.save(JobStore{Jobs: append(jobs, Job{ID: "2", Title: "Backend Engineer", Company: "Globex", Source: "lever", URL: "https://example.test/2"})}); err != nil {
		t.Fatal(err)
	}
	if changed := must(list.reply(r, cfg)); !strings.Contains(string(changed), "Globex") {
		t.Error("a changed list was not made again")
	}
	os.WriteFile(list.file(), []byte("{broken"), 0600)
	if _, err := list.reply(r, cfg); err == nil {
		t.Error("a list that can't be read was served")
	}

	// Through the server, whose replies are held back until a handler returns.
	server := newServer("", traceRequests(http.NewServeMux()))
	body := []byte(strings.Repeat("x", 1000))
	server.Handler = bufferReplies(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusAccepted)
		writeShared(&statusRecorder{ResponseWriter: w}, body)
	}))
	w := httptest.NewRecorder()
	server.Handler.ServeHTTP(w, r)
	if w.Code != http.StatusAccepted || w.Body.String() != string(body) {
		t.Errorf("shared reply: %d, %d bytes", w.Code, w.Body.Len())
	}

	member := httptest.NewRequest("GET", "/api/jobs", nil)
	member.Header.Set("X-Auth-User", "public")
	for i := range 31 {
		w := httptest.NewRecorder()
		handleAPIJobs(w, member)
		var got struct {
			LastUpdated *time.Time `json:"last_updated"`
			Jobs        []TaggedJob
			Config      map[string]any
		}
		if i < 30 && (json.Unmarshal(w.Body.Bytes(), &got) != nil || got.LastUpdated == nil || len(got.Jobs) != 1 || got.Config["Filters"] == nil) {
			t.Fatalf("reply %d: %d %.200s", i, w.Code, w.Body)
		} else if i == 30 && w.Code != 429 {
			t.Error(fmt.Sprint("reply 31: ", w.Code))
		}
	}
}
