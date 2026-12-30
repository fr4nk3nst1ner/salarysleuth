package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func publicFixture(t *testing.T) *int {
	t.Helper()
	oldDir, oldPages, oldSource := config.DataDir, config.Pages, customSearchSource
	oldSearches, oldUsage, oldRecent := searches, publicUsage, recentSearches
	config.DataDir, config.Pages = t.TempDir(), 20
	searches, publicUsage, recentSearches = newSearchRegistry(), newUsageLimiter(), &searchCache{entries: map[string]cachedSearch{}}
	t.Cleanup(func() {
		config.DataDir, config.Pages, customSearchSource = oldDir, oldPages, oldSource
		searches, publicUsage, recentSearches = oldSearches, oldUsage, oldRecent
	})
	t.Setenv("WEB_PUBLIC_SEARCH", "true")
	t.Setenv("WEB_OPEN_SIGNUP", "true")
	t.Setenv("WEB_OPEN_MODE", "")
	t.Setenv("WEB_BEHIND_PROXY", "true")
	writeUsers(t, User{Username: "owner", PasswordHash: "x", Role: "admin", CreatedAt: time.Now()},
		User{Username: "invited", PasswordHash: "x", Role: "user", CreatedAt: time.Now(), CreatedBy: "token:owner"},
		User{Username: "public", PasswordHash: "x", Role: "user", CreatedAt: time.Now(), CreatedBy: signupCreator})
	pages := new(int)
	customSearchSource = func(_ context.Context, query string, n int, source string) sourceOutcome {
		if source == scanSources[0] {
			*pages = n
		}
		return sourceOutcome{Source: source, Status: "success", Final: true, Jobs: []Job{{ID: source + query, Title: query, Source: source}}}
	}
	return pages
}

func writeUsers(t *testing.T, users ...User) {
	t.Helper()
	store := &UserStoreData{Users: map[string]User{}}
	for _, user := range users {
		store.Users[user.Username] = user
	}
	if err := saveUsersUnsafe(store); err != nil {
		t.Fatal(err)
	}
}

type visitor struct {
	address string
	cookies []*http.Cookie
}

func (v *visitor) call(handler http.HandlerFunc, method, target, body string, headers ...string) (int, map[string]interface{}) {
	r := httptest.NewRequest(method, target, strings.NewReader(body))
	r.Header.Set("X-Real-Ip", v.address)
	for i := 0; i+1 < len(headers); i += 2 {
		r.Header.Set(headers[i], headers[i+1])
	}
	for _, cookie := range v.cookies {
		r.AddCookie(cookie)
	}
	w := httptest.NewRecorder()
	handler(w, r)
	v.cookies = append(v.cookies, w.Result().Cookies()...)
	var reply map[string]interface{}
	json.Unmarshal(w.Body.Bytes(), &reply)
	return w.Code, reply
}

func signedIn(username, address string) *visitor {
	return &visitor{address: address, cookies: []*http.Cookie{{Name: sessionCookieName, Value: createSession(username, "user")}}}
}

func (v *visitor) search(query string) (int, map[string]interface{}) {
	code, reply := v.call(allowGuest(handleCustomSearch), "POST", "/api/search", fmt.Sprintf(`{"query":%q}`, query))
	if code == http.StatusOK {
		searches.mu.Lock()
		run := searches.runs[reply["run_id"].(string)]
		searches.mu.Unlock()
		<-run.done
	}
	return code, reply
}

func TestGuestSearchIsPrivateAndSmaller(t *testing.T) {
	pages := publicFixture(t)
	guest, other := &visitor{address: "192.0.2.1"}, &visitor{address: "192.0.2.2"}
	code, reply := guest.search("Registered Nurse")
	if code != 200 || *pages != publicSearchPages {
		t.Fatalf("guest search: %d %v, pages %d", code, reply, *pages)
	}
	target := "/api/search/status?run_id=" + reply["run_id"].(string)
	if code, status := guest.call(allowGuest(handleSearchStatus), "GET", target, ""); code != 200 || status["count"].(float64) != float64(len(scanSources)) {
		t.Fatalf("guest cannot read own search: %d %v", code, status)
	}
	if code, _ := other.call(allowGuest(handleSearchStatus), "GET", target, "", "X-Auth-User", searches.runs[reply["run_id"].(string)].owner); code != 404 {
		t.Fatalf("another guest read it: %d", code)
	}
	if code, _ := other.call(allowGuest(handleCancelSearch), "POST", "/api/search/cancel", `{"run_id":"`+reply["run_id"].(string)+`"}`); code != 404 {
		t.Fatalf("another guest canceled it: %d", code)
	}
	if files, _ := os.ReadDir(historyDir()); len(files) != 0 {
		t.Fatal("guest searches must not be stored")
	}
	if code, _ := guest.call(requireAuth(handleSavedJobs), "GET", "/api/saved", ""); code != 401 {
		t.Fatalf("guest reached account data: %d", code)
	}
	if code, _ := other.call(allowGuest(handleCustomSearch), "POST", "/api/search", `{"query":"abc"}`, "Sec-Fetch-Site", "cross-site"); code != 403 {
		t.Fatalf("another website started a search: %d", code)
	}
	t.Setenv("WEB_PUBLIC_SEARCH", "")
	if code, _ := guest.search("Accountant"); code != 401 {
		t.Fatalf("guest search is off by default: %d", code)
	}
}

func TestPublicSearchLimits(t *testing.T) {
	pages := publicFixture(t)
	for i := 0; i < 5; i++ { // A new cookie each time, as if cleared.
		if code, reply := (&visitor{address: "192.0.2.1"}).search(fmt.Sprintf("job number %d", i)); code != 200 {
			t.Fatalf("search %d: %d %v", i, code, reply)
		}
	}
	guest := &visitor{address: "192.0.2.1"}
	if code, reply := guest.search("one more"); code != 429 || !strings.Contains(reply["error"].(string), "free account") {
		t.Fatalf("limit not applied: %d %v", code, reply)
	}
	if code, reply := guest.search("  JOB  number 1 "); code != 200 || reply["cached"] != true {
		t.Fatalf("a recent search should still work: %d %v", code, reply)
	}
	if code, _ := (&visitor{address: "192.0.2.2"}).search("one more"); code != 200 {
		t.Fatalf("other people are not affected: %d", code)
	}
	member := signedIn("public", "192.0.2.1")
	for i := 0; i < 10; i++ {
		if code, reply := member.search(fmt.Sprintf("member job %d", i)); code != 200 || *pages != publicSearchPages {
			t.Fatalf("member search %d: %d %v, pages %d", i, code, reply, *pages)
		}
	}
	if code, _ := signedIn("public", "192.0.2.9").search("member extra"); code != 429 {
		t.Fatalf("the account limit follows the account: %d", code)
	}
	invited := signedIn("invited", "192.0.2.1")
	for i := 0; i < 12; i++ {
		if code, reply := invited.search(fmt.Sprintf("invited job %d", i)); code != 200 || *pages != 20 {
			t.Fatalf("invited search %d: %d %v, pages %d", i, code, reply, *pages)
		}
	}
	// The site-wide total stops everyone but invited accounts.
	for i := 0; i < 200; i++ {
		publicUsage.take(time.Now(), []usageRule{{allPublicSearches, 1000, 24 * time.Hour}})
	}
	if code, reply := (&visitor{address: "192.0.2.50"}).search("busy day"); code != 429 || reply["error"] != publicSearchBusyReply {
		t.Fatalf("site total: %d %v", code, reply)
	}
	if code, _ := invited.search("busy day"); code != 200 {
		t.Fatalf("invited accounts keep working: %d", code)
	}
}

func TestPublicSearchesLeaveRoomForInvited(t *testing.T) {
	publicFixture(t)
	guest := func(n int) User { return User{Username: fmt.Sprintf("guest:%d", n), Role: guestRole} }
	for i := 0; i < maxPublicSearchWorkers; i++ {
		if _, err := searches.startAs(guest(i), "slow", 5, nil); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := searches.startAs(guest(9), "slow", 5, nil); err == nil {
		t.Fatal("guests took the last place")
	}
	if _, err := searches.startAs(guest(9), "known", 5, []sourceOutcome{{}}); err != nil {
		t.Fatalf("recent results need no place: %v", err)
	}
	for _, name := range []string{"invited", "owner"} {
		if _, err := searches.startAs(User{Username: name, Role: "user"}, "slow", 20, nil); err != nil {
			t.Fatalf("invited account blocked by guests: %v", err)
		}
	}
}

func TestUsageLimiterWindowsUndoAndMemory(t *testing.T) {
	l, now := newUsageLimiter(), time.Now()
	rules := []usageRule{{"a", 2, time.Hour}, {"a", 3, 24 * time.Hour}}
	l.take(now, rules)
	undo, _, _ := l.take(now.Add(time.Minute), rules)
	if _, wait, _ := l.take(now.Add(2*time.Minute), rules); wait != 58*time.Minute {
		t.Fatalf("hourly wait %v", wait)
	}
	undo()
	for _, at := range []time.Duration{3 * time.Minute, 2 * time.Hour} {
		if _, wait, _ := l.take(now.Add(at), rules); wait != 0 {
			t.Fatalf("at %v: wait %v", at, wait)
		}
	}
	if _, wait, _ := l.take(now.Add(4*time.Hour), rules); wait != 20*time.Hour {
		t.Fatalf("daily wait %v", wait)
	}
	total := usageRule{allSignups, 1, 24 * time.Hour}
	l.take(now, []usageRule{total})
	for i := 0; i < maxUsageKeys+100; i++ {
		l.take(now, []usageRule{{fmt.Sprint("k", i), 1, 24 * time.Hour}})
	}
	if len(l.counts) > maxUsageKeys {
		t.Fatalf("%d keys kept", len(l.counts))
	}
	if _, wait, _ := l.take(now, []usageRule{total}); wait == 0 {
		t.Fatal("a flood of addresses cleared the site total")
	}
}

func TestOnlyCompleteSearchesAreReused(t *testing.T) {
	c, now := &searchCache{entries: map[string]cachedSearch{}}, time.Now()
	c.put("Nurse", []sourceOutcome{{Status: "success"}, {Status: "partial"}}, now)
	if c.get("nurse", now) != nil {
		t.Fatal("incomplete search reused")
	}
	c.put("Nurse", []sourceOutcome{{Status: "success"}}, now)
	if c.get(" NURSE ", now) == nil || c.get("nurse", now.Add(searchCacheFor)) != nil {
		t.Fatal("wrong reuse")
	}
	for i := 0; i < 2*maxCachedSearches; i++ {
		c.put(fmt.Sprint(i), []sourceOutcome{{Status: "success"}}, now.Add(time.Duration(i)))
	}
	if len(c.entries) > maxCachedSearches {
		t.Fatal("cache grows without limit")
	}
}

func TestOpenSignup(t *testing.T) {
	publicFixture(t)
	register := func(address, username, extra string) (int, map[string]interface{}) {
		return (&visitor{address: address}).call(handleRegister, "POST", "/api/auth/register", fmt.Sprintf(`{"username":%q,"password":"long enough"%s}`, username, extra))
	}
	code, reply := register("192.0.2.1", "newcomer", `,"role":"admin","created_by":"token:owner"`)
	user := loadUsers().Users["newcomer"]
	if code != 200 || user.Role != "user" || !user.selfRegistered() {
		t.Fatalf("sign-up: %d %v %+v", code, reply, user)
	}
	os.MkdirAll(savedJobsDir(), 0700)
	os.WriteFile(filepath.Join(savedJobsDir(), "departed.json"), []byte(`{"jobs":[]}`), 0600)
	for _, name := range []string{"newcomer", "OWNER", "departed", "Anonymous", "guest:abc", "../x"} {
		if code, _ := register("192.0.2.3", name, ""); code == 200 {
			t.Errorf("%q was accepted", name)
		}
	}
	if code, _ := register("192.0.2.1", "invalid", `,"token":"made-up"`); code != 400 {
		t.Fatalf("a wrong invitation must not become a plain sign-up: %d", code)
	}
	for i, want := range []int{200, 200, 429} { // The first account counts too.
		if code, reply := register("192.0.2.1", fmt.Sprintf("another%d", i), ""); code != want {
			t.Fatalf("sign-up %d: %d %v", i, code, reply)
		}
	}
	member := signedIn("newcomer", "192.0.2.1")
	if code, _ := member.call(requireInvited(handleSchedules), "GET", "/api/alerts/schedules", ""); code != 403 {
		t.Fatalf("self-registered account reached alerts: %d", code)
	}
	if code, _ := signedIn("invited", "192.0.2.1").call(requireInvited(handleSchedules), "GET", "/api/alerts/schedules", ""); code != 200 {
		t.Fatalf("invited account lost alerts: %d", code)
	}
	t.Setenv("WEB_OPEN_SIGNUP", "")
	if code, _ := register("192.0.2.8", "toolate", ""); code != 400 {
		t.Fatalf("sign-up is off by default: %d", code)
	}
}

func TestSignupNeedsAnExistingAdmin(t *testing.T) {
	publicFixture(t)
	os.Remove(userStoreFile())
	for _, mode := range []string{"", "true"} {
		t.Setenv("WEB_OPEN_MODE", mode)
		if code, _ := (&visitor{address: "192.0.2.1"}).call(handleRegister, "POST", "/api/auth/register", `{"username":"first","password":"long enough"}`); code == 200 {
			t.Fatal("a stranger made the first account")
		}
	}
}

func TestAccountStorageIsLimited(t *testing.T) {
	publicFixture(t)
	ensureHistoryDir()
	var entries []SearchHistoryEntry
	for i := 0; i < maxHistoryEntries; i++ {
		entries = append(entries, SearchHistoryEntry{ID: fmt.Sprint(i), Timestamp: time.Now()})
	}
	for i := 0; i < maxStoredResults; i++ {
		entries[i+100].ResultsFile = saveSearchResults(fmt.Sprint("r", i), []int{i})
	}
	if err := replaceHistoryUnsafe("public", entries, nil); err != nil {
		t.Fatal(err)
	}
	if err := addHistoryEntry("public", SearchHistoryEntry{ID: "newest", Timestamp: time.Now(), ResultsFile: saveSearchResults("newest", []int{1})}); err != nil {
		t.Fatal(err)
	}
	kept := getUserHistory("public")
	files, _ := os.ReadDir(searchResultsDir())
	if len(kept) != maxHistoryEntries || kept[0].ID != "newest" || len(files) != maxStoredResults {
		t.Fatalf("kept %d entries, %d results", len(kept), len(files))
	}
	jobs := make([]SavedJob, maxSavedJobs)
	saveUserSavedJobsUnsafe(&UserSavedJobs{Username: "public", Jobs: jobs})
	member := signedIn("public", "192.0.2.1")
	if code, _ := member.call(requireAuth(handleSavedJobs), "POST", "/api/saved", `{"job_id":"x"}`); code != 409 {
		t.Fatalf("saved jobs are unlimited: %d", code)
	}
	if code, _ := member.call(requireAuth(handleSavedJobs), "POST", "/api/saved", `{"job_id":"`+strings.Repeat("x", maxAuthenticatedBody)+`"}`); code != 400 {
		t.Fatalf("a huge request was read: %d", code)
	}
}

// A visitor who asks for a large reply and never reads it must not keep the
// account lock, because a waiting sign-up would then block everyone.
func TestStalledVisitorDoesNotHoldTheAccountLock(t *testing.T) {
	publicFixture(t)
	released := make(chan bool, 1)
	server := httptest.NewServer(newServer("", http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		userStoreMu.RLock()
		defer func() { userStoreMu.RUnlock(); released <- true }()
		w.Write(bytes.Repeat([]byte("x"), 32<<20))
	})).Handler)
	defer server.Close()
	conn, err := net.Dial("tcp", server.Listener.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	io.WriteString(conn, "GET / HTTP/1.1\r\nHost: x\r\n\r\n")
	select {
	case <-released:
	case <-time.After(5 * time.Second):
		t.Fatal("lock held while the visitor reads")
	}
}

func TestBufferedReplyKeepsStatusAndHeaders(t *testing.T) {
	w := httptest.NewRecorder()
	bufferReplies(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.SetCookie(w, &http.Cookie{Name: "a", Value: "b"})
		jsonError(w, "no", http.StatusTeapot)
		w.WriteHeader(http.StatusOK)
	})).ServeHTTP(w, httptest.NewRequest("GET", "/", nil))
	if w.Code != http.StatusTeapot || len(w.Result().Cookies()) != 1 || !strings.Contains(w.Body.String(), "no") {
		t.Fatalf("%d %v %s", w.Code, w.Header(), w.Body)
	}
}

func TestSignupNeverQueuesForTheAccountLock(t *testing.T) {
	publicFixture(t)
	old := signupLockWait
	signupLockWait = 50 * time.Millisecond
	defer func() { signupLockWait = old }()
	userStoreMu.RLock() // An alert is being sent.
	code, _ := (&visitor{address: "192.0.2.1"}).call(handleRegister, "POST", "/api/auth/register", `{"username":"patient","password":"long enough"}`)
	free := userStoreMu.TryRLock()
	if free {
		userStoreMu.RUnlock()
	}
	userStoreMu.RUnlock()
	if code != 503 || !free {
		t.Fatalf("sign-up: %d, others can still read: %v", code, free)
	}
}

func TestSavedDataHasASizeLimit(t *testing.T) {
	publicFixture(t)
	member := signedIn("public", "192.0.2.1")
	save := func(id, title, url string) int {
		body, _ := json.Marshal(map[string]string{"job_id": id, "title": title, "url": url})
		code, _ := member.call(requireAuth(handleSavedJobs), "POST", "/api/saved", string(body))
		return code
	}
	if code := save("long", strings.Repeat("é", 50000/2), "https://example.com"); code != 200 {
		t.Fatalf("save: %d", code)
	}
	if info, err := os.Stat(filepath.Join(savedJobsDir(), "public.json")); err != nil || info.Size() > 4096 {
		t.Fatalf("long text was stored whole: %v %v", info, err)
	}
	if save("url", "x", "https://example.com/"+strings.Repeat("x", maxSavedURL)) != 400 || save(strings.Repeat("i", maxSavedID+1), "x", "") != 400 {
		t.Fatal("oversized link accepted")
	}
	jobs := make([]SavedJob, 900)
	for i := range jobs {
		jobs[i] = SavedJob{JobID: fmt.Sprint(i), URL: strings.Repeat("u", maxSavedBytes/850)}
	}
	saveUserSavedJobsUnsafe(&UserSavedJobs{Username: "public", Jobs: jobs})
	if code := save("one-more", "x", ""); code != 409 {
		t.Fatalf("file grows past its limit: %d", code)
	}
}

func TestChangesAndPollsAreLimitedForThePublic(t *testing.T) {
	publicFixture(t)
	count := func(v *visitor, handler http.HandlerFunc, method string, tries int) (allowed int) {
		for i := 0; i < tries; i++ {
			if code, _ := v.call(handler, method, "/", ""); code != 429 {
				allowed++
			}
		}
		return
	}
	ok := func(w http.ResponseWriter, r *http.Request) {}
	if n := count(signedIn("public", "192.0.2.1"), requireAuth(limitWrites(ok)), "POST", 310); n != 300 {
		t.Fatalf("self-registered changes: %d", n)
	}
	if n := count(signedIn("public", "192.0.2.1"), requireAuth(limitWrites(ok)), "GET", 10); n != 10 {
		t.Fatalf("reading is not a change: %d", n)
	}
	if n := count(signedIn("invited", "192.0.2.1"), requireAuth(limitWrites(ok)), "POST", 310); n != 310 {
		t.Fatalf("invited changes: %d", n)
	}
	if n := count(&visitor{address: "192.0.2.4"}, allowGuest(handleSearchStatus), "GET", 250); n != 240 {
		t.Fatalf("guest polls: %d", n)
	}
	if n := count(signedIn("invited", "192.0.2.4"), requireAuth(handleSearchStatus), "GET", 250); n != 250 {
		t.Fatalf("invited polls: %d", n)
	}
	attempts := &visitor{address: "192.0.2.5"}
	refused := 0
	for i := 0; i < 25; i++ {
		if code, _ := attempts.call(handleRegister, "POST", "/api/auth/register", `{"username":"owner","password":"long enough"}`); code == 429 {
			refused++
		}
	}
	if refused != 5 {
		t.Fatalf("names can be checked without limit: %d refused", refused)
	}
}

func TestSeveralAccountsShareTheirAddressLimit(t *testing.T) {
	now, l := time.Now(), newUsageLimiter()
	allowed := 0
	for i := 0; i < 90; i++ {
		user := User{Username: fmt.Sprint("m", i%3), Role: "user", CreatedBy: signupCreator}
		if _, wait, _ := l.take(now.Add(time.Duration(i)*10*time.Minute), newSearchRules(user, "192.0.2.1")); wait == 0 {
			allowed++
		}
	}
	if allowed != 40 {
		t.Fatalf("three accounts at one address made %d searches", allowed)
	}
}

func TestInvitedSearchesStayPrivateAndKept(t *testing.T) {
	publicFixture(t)
	invited := signedIn("invited", "192.0.2.1")
	_, first := invited.search("secret plan")
	if code, reply := (&visitor{address: "192.0.2.2"}).search("secret plan"); code != 200 || reply["cached"] != false {
		t.Fatalf("a guest can tell what invited people searched: %d %v", code, reply)
	}
	if _, reply := invited.search("secret plan"); reply["cached"] != false {
		t.Fatal("invited accounts get a fresh search")
	}
	_, last := invited.search("another")
	for i := 0; i < 130; i++ {
		run, err := searches.startAs(User{Username: fmt.Sprintf("guest:%d", i), Role: guestRole}, "known", 5, []sourceOutcome{{}})
		if err != nil {
			t.Fatal(err)
		}
		searches.finish(run.id)
	}
	if code, _ := invited.call(requireAuth(handleSearchStatus), "GET", "/api/search/status?run_id="+last["run_id"].(string), ""); code != 200 {
		t.Fatalf("guests pushed out an invited search: %d (first %v)", code, first["run_id"])
	}
}

func TestPublicResultsAreCapped(t *testing.T) {
	publicFixture(t)
	customSearchSource = func(_ context.Context, query string, _ int, source string) sourceOutcome {
		out := sourceOutcome{Source: source, Status: "success", Final: true}
		for i := 0; i < maxPublicJobsPerSource+50; i++ {
			out.Jobs = append(out.Jobs, Job{ID: fmt.Sprint(source, i), Title: query, Source: source})
		}
		return out
	}
	guest := &visitor{address: "192.0.2.1"}
	_, reply := guest.search("the")
	_, status := guest.call(allowGuest(handleSearchStatus), "GET", "/api/search/status?run_id="+reply["run_id"].(string), "")
	if len(status["results"].([]interface{})) != maxPublicJobsPerSource*len(scanSources) || status["limited"] == nil {
		t.Fatalf("results not capped: %v", status["count"])
	}
}
