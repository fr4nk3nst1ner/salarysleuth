package main

import (
	"bytes"
	"context"
	"encoding/hex"
	"fmt"
	"log"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"testing"
	"time"
)

func freshLoginLimit(t *testing.T) {
	t.Helper()
	old := loginLimit
	loginLimit = newLoginLimiter()
	t.Cleanup(func() { loginLimit = old })
}

func postLogin(user, password, from string, headers map[string]string) *httptest.ResponseRecorder {
	request := httptest.NewRequest("POST", "/api/auth/login", strings.NewReader(fmt.Sprintf(`{"username":%q,"password":%q}`, user, password)))
	request.RemoteAddr = from + ":1234"
	for name, value := range headers {
		request.Header.Set(name, value)
	}
	response := httptest.NewRecorder()
	handleLoginAPI(response, request)
	for _, cookie := range response.Result().Cookies() {
		deleteSession(cookie.Value)
	}
	return response
}

func seedOldAccount(t *testing.T) string {
	t.Helper()
	salt := []byte("0123456789abcdef0123456789abcdef")
	hash := hex.EncodeToString(salt) + "$" + hex.EncodeToString(oldPasswordKey("correct horse", salt))
	store := &UserStoreData{Users: map[string]User{"owner": {Username: "owner", PasswordHash: hash, Role: "admin", CreatedAt: time.Now()}}}
	if err := saveUsersUnsafe(store); err != nil {
		t.Fatal(err)
	}
	return hash
}

// Written by the released version, to prove existing accounts still sign in.
func TestOldPasswordFormatIsUnchanged(t *testing.T) {
	const stored = "f02b2fe4ec27643dd00383feba1b194fbac67c9616214ecae8b0f9551bd59dda$d22100423a4d07a4341c9a030f25fa5c72d5feb1929778bf7c866b819a29cd0d"
	if !verifyPassword("correct horse", stored) || verifyPassword("wrong", stored) {
		t.Fatal("a password saved by the previous version is not accepted correctly")
	}
}

func TestLoginUpgradesOldPassword(t *testing.T) {
	phase1Data(t)
	freshLoginLimit(t)
	old := seedOldAccount(t)
	if code := postLogin("owner", "wrong", "192.0.2.1", nil).Code; code != 401 {
		t.Fatalf("wrong password: %d", code)
	}
	if loadUsersUnsafe().Users["owner"].PasswordHash != old {
		t.Fatal("a failed sign-in changed the stored password")
	}
	for i := 0; i < 2; i++ { // Before and after the upgrade.
		if code := postLogin("owner", "correct horse", "192.0.2.1", nil).Code; code != 200 {
			t.Fatalf("sign-in %d: %d", i, code)
		}
		if hash := loadUsersUnsafe().Users["owner"].PasswordHash; passwordNeedsUpgrade(hash) {
			t.Fatal("password was not upgraded")
		}
	}
	if postLogin("owner", "wrong", "192.0.2.1", nil).Code != 401 {
		t.Fatal("wrong password accepted after the upgrade")
	}
}

func TestLoginSurvivesFailedUpgradeSave(t *testing.T) {
	phase1Data(t)
	freshLoginLimit(t)
	old := seedOldAccount(t)
	rename := storeRename
	storeRename = func(string, string) error { return os.ErrPermission }
	defer func() { storeRename = rename }()
	if code := postLogin("owner", "correct horse", "192.0.2.1", nil).Code; code != 200 {
		t.Fatalf("sign-in failed because the upgrade could not be saved: %d", code)
	}
	if loadUsersUnsafe().Users["owner"].PasswordHash != old {
		t.Fatal("stored password changed")
	}
}

func TestMalformedPasswordHashesAreRefused(t *testing.T) {
	for _, stored := range []string{"", "$", "a$b", "00$", "$$$", "pbkdf2-sha256$0$00$00", "pbkdf2-sha256$-1$00$00", "pbkdf2-sha256$999999999$00$00", "other$1$00$00"} {
		if verifyPassword("", stored) {
			t.Errorf("%q accepted", stored)
		}
	}
}

func TestLoginLimitPerAddress(t *testing.T) {
	phase1Data(t)
	freshLoginLimit(t)
	seedOldAccount(t)
	now := time.Now()
	for i := 0; i < loginFailsPerAddress; i++ {
		if _, wait := loginLimit.begin("192.0.2.1", fmt.Sprint("name", i), now); wait != 0 {
			t.Fatalf("attempt %d blocked early", i)
		}
	}
	blocked := postLogin("owner", "correct horse", "192.0.2.1", nil)
	if blocked.Code != http.StatusTooManyRequests || blocked.Header().Get("Retry-After") == "" || !strings.Contains(blocked.Body.String(), "Too many failed") {
		t.Fatalf("not limited: %d %s", blocked.Code, blocked.Body)
	}
	// Without WEB_BEHIND_PROXY a visitor can't pick a new address by header.
	if postLogin("owner", "correct horse", "192.0.2.1", map[string]string{"X-Real-Ip": "198.51.100.7", "X-Forwarded-For": "198.51.100.7"}).Code != 429 {
		t.Fatal("a made-up header avoided the limit")
	}
	if postLogin("owner", "correct horse", "192.0.2.2", nil).Code != 200 {
		t.Fatal("another address was blocked too")
	}
	if _, wait := loginLimit.begin("192.0.2.1", "owner", now.Add(loginWindow)); wait != 0 {
		t.Fatal("limit did not expire")
	}
}

func TestLoginLimitPerAccountAndParallel(t *testing.T) {
	limiter := newLoginLimiter()
	now := time.Now()
	var group sync.WaitGroup
	var mu sync.Mutex
	allowed := 0
	for i := 0; i < 3*loginFailsPerAccount; i++ {
		group.Add(1)
		go func(i int) {
			defer group.Done()
			if _, wait := limiter.begin(fmt.Sprint("address", i), "owner", now); wait == 0 {
				mu.Lock()
				allowed++
				mu.Unlock()
			}
		}(i)
	}
	group.Wait()
	if allowed != loginFailsPerAccount {
		t.Fatalf("%d attempts allowed on one account", allowed)
	}
}

func TestSuccessfulLoginsAreNotCounted(t *testing.T) {
	limiter := newLoginLimiter()
	for i := 0; i < 3*loginFailsPerAddress; i++ {
		undo, wait := limiter.begin("192.0.2.1", "owner", time.Now())
		if wait != 0 {
			t.Fatalf("sign-in %d blocked", i)
		}
		undo()
	}
	if len(limiter.tries) != 0 {
		t.Fatal("successful sign-ins left counts behind")
	}
}

func TestFullLoginLimitStillLetsPeopleIn(t *testing.T) {
	limiter := newLoginLimiter()
	now := time.Now()
	for i := 0; i < loginMaxKeys; i++ {
		limiter.begin(fmt.Sprint(i), fmt.Sprint(i), now)
	}
	if len(limiter.tries) > loginMaxKeys {
		t.Fatalf("%d entries kept", len(limiter.tries))
	}
	if _, wait := limiter.begin("new", "new", now); wait != 0 {
		t.Fatal("a full table refused everyone")
	}
	limiter.begin("later", "later", now.Add(loginWindow))
	if len(limiter.tries) > loginMaxKeys {
		t.Fatal("table grew past its limit")
	}
}

func TestLoginLimitPerIPv6Network(t *testing.T) {
	limiter := newLoginLimiter()
	now := time.Now()
	for i := 0; i < loginFailsPerNetwork; i++ {
		if _, wait := limiter.begin(fmt.Sprintf("2001:db8:1:%x::/64", i), fmt.Sprint(i), now); wait != 0 {
			t.Fatalf("attempt %d blocked early", i)
		}
	}
	if _, wait := limiter.begin("2001:db8:1:ffff::/64", "x", now); wait == 0 {
		t.Fatal("one /48 avoided the limit by changing address")
	}
	if _, wait := limiter.begin("2001:db8:2:1::/64", "x", now); wait != 0 {
		t.Fatal("another network was blocked")
	}
}

func TestStrangersCannotLockOutKnownAddress(t *testing.T) {
	phase1Data(t)
	freshLoginLimit(t)
	seedOldAccount(t)
	if postLogin("owner", "correct horse", "192.0.2.1", nil).Code != 200 {
		t.Fatal("first sign-in failed")
	}
	for i := 0; i < loginFailsPerAccount; i++ {
		loginLimit.begin(fmt.Sprint("stranger", i), "owner", time.Now())
	}
	if postLogin("owner", "correct horse", "192.0.2.2", nil).Code != 429 {
		t.Fatal("account limit did not apply to a new address")
	}
	if postLogin("owner", "correct horse", "192.0.2.1", nil).Code != 200 {
		t.Fatal("strangers locked the owner out")
	}
	for i := 0; i < loginFailsPerAddress; i++ {
		loginLimit.begin("192.0.2.1", "owner", time.Now())
	}
	if postLogin("owner", "correct horse", "192.0.2.1", nil).Code != 429 {
		t.Fatal("a known address may guess without limit")
	}
}

// An alert being sent holds the account read lock. Sign-ins must neither wait
// for it nor queue a writer, which would block every other signed-in request.
func TestLoginDoesNotWaitForAlertBeingSent(t *testing.T) {
	phase1Data(t)
	freshLoginLimit(t)
	old := seedOldAccount(t)
	userStoreMu.RLock()
	done := make(chan [2]int, 1)
	go func() {
		done <- [2]int{postLogin("owner", "wrong", "192.0.2.1", nil).Code, postLogin("owner", "correct horse", "192.0.2.1", nil).Code}
	}()
	select {
	case codes := <-done:
		userStoreMu.RUnlock()
		if codes != [2]int{401, 200} {
			t.Fatalf("got %v", codes)
		}
	case <-time.After(20 * time.Second):
		userStoreMu.RUnlock()
		t.Fatal("sign-in waited for the account lock")
	}
	if loadUsersUnsafe().Users["owner"].PasswordHash != old {
		t.Fatal("password file written without the lock")
	}
}

func TestQueuedLoginStopsWhenVisitorLeaves(t *testing.T) {
	phase1Data(t)
	freshLoginLimit(t)
	seedOldAccount(t)
	for i := 0; i < cap(passwordChecks); i++ {
		passwordChecks <- struct{}{}
		defer func() { <-passwordChecks }()
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	request := httptest.NewRequest("POST", "/api/auth/login", strings.NewReader(`{"username":"owner","password":"x"}`)).WithContext(ctx)
	started := time.Now()
	handleLoginAPI(httptest.NewRecorder(), request)
	if time.Since(started) > passwordCheckWait/2 {
		t.Fatal("kept waiting after the visitor left")
	}
	if len(loginLimit.tries) != 0 {
		t.Fatal("an unchecked attempt was counted")
	}
}

func TestClientAddress(t *testing.T) {
	for _, test := range []struct{ behindProxy, remote, header, want string }{
		{"", "192.0.2.1:9", "198.51.100.7", "192.0.2.1"},
		{"true", "172.20.0.5:9", "198.51.100.7", "198.51.100.7"},
		{"true", "172.20.0.5:9", "", "172.20.0.5"},
		{"true", "172.20.0.5:9", "bad\nvalue", "unknown"},
		{"", "[2001:db8:1:2:3:4:5:6]:9", "", "2001:db8:1:2::/64"},
		{"", "[::ffff:192.0.2.1]:9", "", "192.0.2.1"},
	} {
		t.Setenv("WEB_BEHIND_PROXY", test.behindProxy)
		request := httptest.NewRequest("GET", "/", nil)
		request.RemoteAddr = test.remote
		request.Header.Set("X-Real-Ip", test.header)
		if got := clientAddress(request); got != test.want {
			t.Errorf("%+v: got %s", test, got)
		}
	}
}

func TestSessionCookieIsHTTPSOnlyBehindHTTPS(t *testing.T) {
	phase1Data(t)
	freshLoginLimit(t)
	seedOldAccount(t)
	for proto, want := range map[string]bool{"https": true, "http": false, "": false} {
		cookies := postLogin("owner", "correct horse", "192.0.2.1", map[string]string{"X-Forwarded-Proto": proto}).Result().Cookies()
		if len(cookies) != 1 || cookies[0].Secure != want || !cookies[0].HttpOnly {
			t.Errorf("proto %q: %+v", proto, cookies)
		}
	}
}

func TestFailedLoginLogOmitsUnknownNames(t *testing.T) {
	phase1Data(t)
	freshLoginLimit(t)
	seedOldAccount(t)
	var output bytes.Buffer
	previous := log.Writer()
	log.SetOutput(&output)
	defer log.SetOutput(previous)
	postLogin("my-secret-password", "x", "192.0.2.1", nil)
	postLogin("owner", "typed-password", "192.0.2.1", nil)
	text := output.String()
	if strings.Contains(text, "my-secret-password") || strings.Contains(text, "typed-password") {
		t.Fatal("log contains what was typed")
	}
	if !strings.Contains(text, "unknown account (from 192.0.2.1)") || !strings.Contains(text, "owner (from 192.0.2.1)") {
		t.Fatalf("failures not logged: %s", text)
	}
}
