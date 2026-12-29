package main

import (
	"fmt"
	"net/http"
	"os"
	"strings"
	"testing"
	"time"
)

func TestAccountRecovery(t *testing.T) {
	publicFixture(t)
	t.Setenv("WEB_OPEN_SIGNUP", "true")
	person := &visitor{address: "192.0.2.7"}
	code, reply := person.call(handleRegister, "POST", "/api/auth/register", `{"username":"forgetful","password":"first-password"}`)
	recovery, _ := reply["recovery_code"].(string)
	if code != 200 || len(recovery) != 23 {
		t.Fatal(code, reply)
	}
	if data, _ := os.ReadFile(userStoreFile()); strings.Contains(string(data), strings.ReplaceAll(recovery, "-", "")) || strings.Contains(string(data), recovery) {
		t.Fatal("the code itself was stored")
	}
	reset := func(name, code, password string) (int, map[string]interface{}) {
		return person.call(handleResetPassword, "POST", "/api/auth/reset", fmt.Sprintf(`{"username":%q,"code":%q,"password":%q}`, name, code, password))
	}
	login := func(password string) int {
		status, _ := (&visitor{address: "192.0.2.8"}).call(handleLoginAPI, "POST", "/api/auth/login", fmt.Sprintf(`{"username":"forgetful","password":%q}`, password))
		return status
	}
	for _, try := range [][2]string{{"forgetful", "AAAAA-AAAAA-AAAAA-AAAAA"}, {"nobody", recovery}, {"public", recovery}, {"public", ""}} {
		if status, reply := reset(try[0], try[1], "other-password"); status != 401 || reply["error"] != wrongResetMessage {
			t.Errorf("%v: %d %v", try, status, reply)
		}
	}
	if status, _ := reset("forgetful", recovery, "short"); status != 400 {
		t.Error("short password", status)
	}
	old := signedIn("forgetful", "192.0.2.9")
	status, reply := reset("forgetful", " "+strings.ToLower(recovery)+" ", "second-password")
	if status != 200 || login("first-password") != 401 || login("second-password") != 200 {
		t.Fatal("reset", status, reply)
	}
	if status, _ := old.call(requireAuth(handleAccount), "GET", "/api/account", ""); status != 401 {
		t.Error("a session survived the reset")
	}
	if status, _ := person.call(requireAuth(handleAccount), "GET", "/api/account", ""); status != 200 {
		t.Error("not signed in after the reset", status)
	}
	if status, _ := reset("forgetful", recovery, "third-password"); status != 401 {
		t.Error("a code worked twice")
	}
	for range resetTriesPerHour {
		reset("forgetful", "x", "third-password")
	}
	if status, _ := reset("forgetful", reply["recovery_code"].(string), "third-password"); status != 429 {
		t.Error("codes can be guessed without limit", status)
	}
}

func TestAdminResetCode(t *testing.T) {
	publicFixture(t)
	users := loadUsers().Users
	adminUser := User{Username: "boss", Role: "admin", PasswordHash: noAccountHash, CreatedAt: time.Now()}
	writeUsers(t, users["public"], adminUser)
	admin, member := signedIn("boss", "192.0.2.1"), signedIn("public", "192.0.2.2")
	ask := func(v *visitor, name string) (int, map[string]interface{}) {
		return v.call(requireAdmin(handleAdminUsers), "POST", "/api/admin/users", `{"username":"`+name+`"}`)
	}
	if status, _ := ask(member, "public"); status != 403 {
		t.Error("not only for admins", status)
	}
	if status, _ := ask(admin, "boss"); status != 403 {
		t.Error("an admin's password can be reset by an admin", status)
	}
	status, reply := ask(admin, "public")
	code, _ := reply["code"].(string)
	user := loadUsers().Users["public"]
	if status != 200 || !user.codeOpens(code, time.Now()) || user.codeOpens(code, time.Now().Add(25*time.Hour)) {
		t.Fatal(status, reply)
	}
	if status, _ := (&visitor{address: "192.0.2.3"}).call(handleResetPassword, "POST", "/api/auth/reset", `{"username":"public","code":"`+code+`","password":"new-password"}`); status != 200 {
		t.Error(status)
	}
	if loadUsers().Users["public"].codeOpens(code, time.Now()) {
		t.Error("the code still works")
	}
}

func TestOwnAccountChanges(t *testing.T) {
	publicFixture(t)
	hash, err := hashPassword("right-password")
	if err != nil {
		t.Fatal(err)
	}
	writeUsers(t, User{Username: "public", Role: "admin", PasswordHash: hash, CreatedAt: time.Now().In(time.FixedZone("", 3*3600+900))}, User{Username: "other", Role: "user", PasswordHash: noAccountHash, CreatedAt: time.Now()})
	member, elsewhere := signedIn("public", "192.0.2.1"), signedIn("public", "192.0.2.2")
	change := func(body string) (int, map[string]interface{}) {
		return member.call(requireAuth(handleAccount), "POST", "/api/account", body)
	}
	for body, want := range map[string]int{
		`{"action":"password","password":"wrong","new_password":"next-password"}`:  403,
		`{"action":"password","password":"right-password","new_password":"short"}`: 400,
		`{"action":"promote","password":"right-password"}`:                         400,
		`{"action":"delete","password":"wrong"}`:                                   403,
		`{"action":"delete","password":"right-password"}`:                          400, // The only admin.
	} {
		if status, reply := change(body); status != want {
			t.Errorf("%s: %d %v", body, status, reply)
		}
	}
	status, reply := change(`{"action":"recovery","password":"right-password"}`)
	if code, _ := reply["recovery_code"].(string); status != 200 || !loadUsers().Users["public"].codeOpens(code, time.Now()) {
		t.Error(status, reply)
	}
	stolen := reply["recovery_code"].(string)
	member.cookies = member.cookies[:1]
	if status, reply := change(`{"action":"password","password":"right-password","new_password":"next-password"}`); status != 200 {
		t.Fatal(status, reply)
	}
	if loadUsers().Users["public"].codeOpens(stolen, time.Now()) {
		t.Error("an old recovery code survived a password change")
	}
	if status, _ := elsewhere.call(requireAuth(handleAccount), "GET", "/api/account", ""); status != 401 {
		t.Error("another session survived a password change")
	}
	member.cookies = member.cookies[len(member.cookies)-1:]

	// Deleting removes everything kept for the account, and nothing else.
	user := loadUsers().Users["public"]
	user.Role = "user"
	writeUsers(t, user, User{Username: "other", Role: "admin", PasswordHash: noAccountHash, CreatedAt: time.Now()})
	for _, name := range []string{"public", "other"} {
		saveUserSavedJobsUnsafe(&UserSavedJobs{Username: name, Jobs: []SavedJob{{JobID: "a"}}})
		addHistoryEntry(name, SearchHistoryEntry{ID: "h" + name, Timestamp: time.Now(), ResultsFile: saveSearchResults("h"+name, []int{1})})
		writeStore(userAlertFile(name), []byte("{}"))
		writeStore(userEmailAlertsFile(name), []byte("{}"))
	}
	if status, reply := change(`{"action":"delete","password":"next-password"}`); status != 200 {
		t.Fatal(status, reply)
	}
	for _, name := range []string{"public", "other"} {
		for _, file := range []string{userSavedJobsFile(name), userHistoryFile(name), userAlertFile(name), userEmailAlertsFile(name), searchResultsDir() + "/h" + name + ".json"} {
			if _, err := os.Stat(file); os.IsNotExist(err) != (name == "public") {
				t.Errorf("%s: %v", file, err)
			}
		}
	}
	if status, _ := member.call(requireAuth(handleAccount), "GET", "/api/account", ""); status != 401 {
		t.Error("still signed in")
	}
}

func TestAccountChangesNeverQueueForTheLock(t *testing.T) {
	publicFixture(t)
	defer func(wait time.Duration) { signupLockWait = wait }(signupLockWait)
	signupLockWait = 50 * time.Millisecond
	user := loadUsers().Users["public"]
	userStoreMu.RLock() // As while a message is being sent.
	err := changeUser(user, func(*User) error { return nil })
	_, deleteErr := deleteOwnAccount(user)
	userStoreMu.RUnlock()
	if err != errAccountsBusy || deleteErr != errAccountsBusy {
		t.Error(err, deleteErr)
	}
}

func TestRemovedAdminGetsNoResetCode(t *testing.T) {
	publicFixture(t)
	public := loadUsers().Users["public"]
	writeUsers(t, public, User{Username: "boss", Role: "admin", PasswordHash: noAccountHash, CreatedAt: time.Now()})
	status, reply := signedIn("boss", "192.0.2.1").call(requireAdmin(func(w http.ResponseWriter, r *http.Request) {
		writeUsers(t, public)
		adminResetCode(w, r)
	}), "POST", "/api/admin/users", `{"username":"public"}`)
	if status != 409 || reply["code"] != nil || loadUsers().Users["public"].ResetHash != "" {
		t.Error(status, reply)
	}
}

func TestLastAccountStays(t *testing.T) {
	publicFixture(t)
	public := loadUsers().Users["public"]
	writeUsers(t, public)
	if refused, err := deleteOwnAccount(public); refused == "" || err != nil || len(loadUsers().Users) != 1 {
		t.Error(refused, err)
	}
}
