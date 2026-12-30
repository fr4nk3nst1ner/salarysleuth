package main

import (
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base32"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/http"
	"os"
	"strconv"
	"strings"
	"time"
)

// Accounts have no email address, so a lost password is replaced with a code:
// the account's own recovery code, or a short-lived one from an admin.

const (
	resetCodeLife     = 24 * time.Hour
	resetTriesPerHour = 10
	wrongResetMessage = "That username and code don't match, or the code has expired."
)

var recoveryEncoding = base32.NewEncoding("ABCDEFGHJKLMNPQRSTUVWXYZ23456789").WithPadding(base32.NoPadding)

// newRecoveryCode returns a code with 100 random bits, and what to store. That
// is far too many to guess, so a plain hash is enough.
func newRecoveryCode() (code, hash string) {
	random := make([]byte, 13)
	rand.Read(random)
	text := recoveryEncoding.EncodeToString(random)[:20]
	return strings.Join([]string{text[:5], text[5:10], text[10:15], text[15:]}, "-"), hashRecoveryCode(text)
}

func hashRecoveryCode(code string) string {
	code = strings.Map(func(c rune) rune {
		if c == '-' || c == ' ' {
			return -1
		}
		return c
	}, strings.ToUpper(code))
	sum := sha256.Sum256([]byte(code))
	return hex.EncodeToString(sum[:])
}

func (u User) codeOpens(code string, now time.Time) bool {
	given := []byte(hashRecoveryCode(code))
	own := u.RecoveryHash != "" && subtle.ConstantTimeCompare(given, []byte(u.RecoveryHash)) == 1
	admin := u.ResetHash != "" && now.Before(u.ResetExpires) && subtle.ConstantTimeCompare(given, []byte(u.ResetHash)) == 1
	return own || admin
}

func passwordProblem(password string) string {
	if len(password) < 8 || len(password) > maxPasswordLength {
		return fmt.Sprintf("Password must be 8 to %d characters", maxPasswordLength)
	}
	return ""
}

// passwordTurn waits for a turn at the slow password step.
func passwordTurn(w http.ResponseWriter, r *http.Request) bool {
	select {
	case passwordChecks <- struct{}{}:
		return true
	case <-r.Context().Done():
	case <-time.After(passwordCheckWait):
		jsonError(w, "The site is busy. Try again in a moment.", http.StatusServiceUnavailable)
	}
	return false
}

func tooManyTries(w http.ResponseWriter, rules []usageRule) (undo func(), stopped bool) {
	undo, wait, _ := publicUsage.take(time.Now(), rules)
	if wait > 0 {
		w.Header().Set("Retry-After", strconv.Itoa(int(wait/time.Second)+1))
		jsonError(w, fmt.Sprintf("Too many tries. Try again in %s.", waitText(wait)), http.StatusTooManyRequests)
	}
	return undo, wait > 0
}

var (
	errAccountChanged = errors.New("The account changed meanwhile. Try again.")
	errAccountsBusy   = errors.New("The site is busy. Try again in a moment.")
)

func sameUser(a, b User) bool {
	return a.CreatedAt.Equal(b.CreatedAt) && a.Role == b.Role && a.PasswordHash == b.PasswordHash &&
		a.RecoveryHash == b.RecoveryHash && a.ResetHash == b.ResetHash
}

// changeUser saves a change to the account as it was when checked.
func changeUser(checked User, change func(*User) error) error {
	if !lockAccountsForSignup() { // Never queue: that would block everyone else.
		return errAccountsBusy
	}
	defer userStoreMu.Unlock()
	store, err := readUsersUnsafe()
	if err != nil {
		return err
	}
	user, exists := store.Users[checked.Username]
	if !exists || !sameUser(user, checked) {
		return errAccountChanged
	}
	if err := change(&user); err != nil {
		return err
	}
	store.Users[user.Username] = user
	if err := saveUsersUnsafe(store); err != nil {
		return err
	}
	if user.PasswordHash != checked.PasswordHash {
		dropSessions(user.Username, "") // Under the lock, so no sign-in slips past.
	}
	return nil
}

func accountChangeFailed(w http.ResponseWriter, err error) {
	if errors.Is(err, errAccountChanged) {
		jsonError(w, err.Error(), http.StatusConflict)
		return
	}
	if errors.Is(err, errAccountsBusy) {
		jsonError(w, err.Error(), http.StatusServiceUnavailable)
		return
	}
	storeError(w, "accounts", err)
}

func dropSessions(username, except string) {
	sessionMu.Lock()
	defer sessionMu.Unlock()
	for token, session := range sessions {
		if session.Username == username && token != except {
			delete(sessions, token)
		}
	}
}

func signIn(w http.ResponseWriter, r *http.Request, user User) {
	http.SetCookie(w, &http.Cookie{
		Name:     sessionCookieName,
		Value:    createSession(user.Username, user.Role),
		Path:     "/",
		HttpOnly: true,
		Secure:   sentOverHTTPS(r),
		SameSite: http.SameSiteLaxMode,
		MaxAge:   int(sessionMaxAge.Seconds()),
	})
}

// handleResetPassword sets a new password for someone holding a code.
func handleResetPassword(w http.ResponseWriter, r *http.Request) {
	if !authenticationAvailable(w) {
		return
	}
	if r.Method != http.MethodPost {
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}
	var req struct {
		Username string `json:"username"`
		Code     string `json:"code"`
		Password string `json:"password"`
	}
	if fromAnotherSite(r) || json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096)).Decode(&req) != nil {
		jsonError(w, "Invalid request", http.StatusBadRequest)
		return
	}
	if problem := passwordProblem(req.Password); problem != "" {
		jsonError(w, problem, http.StatusBadRequest)
		return
	}
	address := clientAddress(r)
	if _, stopped := tooManyTries(w, addressRules("reset", address, resetTriesPerHour, time.Hour)); stopped {
		return
	}
	user, exists := loadUsers().Users[strings.TrimSpace(req.Username)]
	if !exists || !user.codeOpens(req.Code, time.Now()) {
		log.Printf("Password reset refused (from %s)", address)
		jsonError(w, wrongResetMessage, http.StatusUnauthorized)
		return
	}
	if !passwordTurn(w, r) {
		return
	}
	hash, err := hashPassword(req.Password)
	<-passwordChecks
	if err != nil {
		jsonError(w, "Internal error", http.StatusInternalServerError)
		return
	}
	code, recovery := newRecoveryCode() // The old one may have been seen.
	if err := changeUser(user, func(u *User) error {
		u.PasswordHash, u.RecoveryHash, u.ResetHash, u.ResetExpires = hash, recovery, "", time.Time{}
		return nil
	}); err != nil {
		accountChangeFailed(w, err)
		return
	}
	log.Printf("Password reset: %s", user.Username)
	signIn(w, r, user)
	replyJSON(w, map[string]interface{}{"success": true, "recovery_code": code})
}

// handleAccount lets people manage their own account. Every change needs the
// password, because a session may have been left open on a shared computer.
func handleAccount(w http.ResponseWriter, r *http.Request) {
	user, exists := loadUsers().Users[requestUser(r).Username]
	if !exists || !user.CreatedAt.Equal(requestUser(r).CreatedAt) {
		jsonError(w, "There is no account to change", http.StatusNotFound)
		return
	}
	if r.Method == http.MethodGet {
		replyJSON(w, map[string]interface{}{"username": user.Username, "has_recovery_code": user.RecoveryHash != ""})
		return
	}
	if r.Method != http.MethodPost {
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}
	var req struct {
		Action      string `json:"action"`
		Password    string `json:"password"`
		NewPassword string `json:"new_password"`
	}
	if fromAnotherSite(r) || json.NewDecoder(r.Body).Decode(&req) != nil || (req.Action != "password" && req.Action != "recovery" && req.Action != "delete") {
		jsonError(w, "Invalid request", http.StatusBadRequest)
		return
	}
	if req.Action == "password" {
		if problem := passwordProblem(req.NewPassword); problem != "" {
			jsonError(w, "New p"+problem[1:], http.StatusBadRequest)
			return
		}
	}
	undo, stopped := tooManyTries(w, []usageRule{{"account-password:" + user.Username, 10, time.Hour}})
	if stopped {
		return
	}
	if !passwordTurn(w, r) {
		undo()
		return
	}
	valid := verifyPassword(req.Password, user.PasswordHash)
	hash, err := "", error(nil)
	if valid && req.Action == "password" {
		hash, err = hashPassword(req.NewPassword)
	}
	<-passwordChecks
	if err != nil {
		jsonError(w, "Internal error", http.StatusInternalServerError)
		return
	}
	if !valid {
		jsonError(w, "That isn't your current password", http.StatusForbidden)
		return
	}
	undo() // Only wrong passwords count.

	reply := map[string]interface{}{"success": true}
	switch req.Action {
	case "password": // Codes made with the old password must stop working too.
		code, recovery := newRecoveryCode()
		reply["recovery_code"] = code
		if err = changeUser(user, func(u *User) error {
			u.PasswordHash, u.RecoveryHash, u.ResetHash, u.ResetExpires = hash, recovery, "", time.Time{}
			return nil
		}); err == nil {
			signIn(w, r, user) // Every other session has just ended.
		}
	case "recovery":
		code, recovery := newRecoveryCode()
		reply["recovery_code"] = code
		err = changeUser(user, func(u *User) error { u.RecoveryHash = recovery; return nil })
	case "delete":
		var refused string
		if refused, err = deleteOwnAccount(user); refused != "" {
			jsonError(w, refused, http.StatusBadRequest)
			return
		}
	}
	if err != nil {
		accountChangeFailed(w, err)
		return
	}
	log.Printf("Account %s: %s changed by its owner", user.Username, req.Action)
	replyJSON(w, reply)
}

// deleteOwnAccount removes the account and everything saved for it.
func deleteOwnAccount(checked User) (refused string, err error) {
	if !lockAccountsForSignup() {
		return "", errAccountsBusy
	}
	defer userStoreMu.Unlock()
	store, err := readUsersUnsafe()
	if err != nil {
		return "", err
	}
	if current, exists := store.Users[checked.Username]; !exists || !sameUser(current, checked) {
		return "", errAccountChanged
	}
	delete(store.Users, checked.Username)
	if len(store.Users) == 0 { // Without accounts the site could become open to all.
		return "This is the only account, so it can't be deleted", nil
	}
	if checked.Role == "admin" {
		admins := 0
		for _, user := range store.Users {
			if user.Role == "admin" {
				admins++
			}
		}
		if admins == 0 {
			return "You are the only admin, so this account can't be deleted", nil
		}
	}
	if err := saveUsersUnsafe(store); err != nil {
		return "", err
	}
	name := checked.Username
	dropSessions(name, "")
	searches.revokeOwner(name)

	// If a file can't be removed, its name stays taken, so nobody else can
	// sign up and read it.
	remove := func(lock, unlock func(), file string) {
		lock()
		defer unlock()
		if err := os.Remove(file); err != nil && !os.IsNotExist(err) {
			log.Printf("Deleting account %s: %v", name, err)
		}
	}
	if err := clearUserHistory(name); err != nil { // Also removes the saved results.
		log.Printf("Deleting account %s: %v", name, err)
	} else {
		remove(historyMu.Lock, historyMu.Unlock, userHistoryFile(name))
	}
	remove(savedJobsMu.Lock, savedJobsMu.Unlock, userSavedJobsFile(name))
	remove(alertsMu.Lock, alertsMu.Unlock, userAlertFile(name))
	remove(profilesMu.Lock, profilesMu.Unlock, userProfileFile(name))
	remove(emailAlertsMu.Lock, emailAlertsMu.Unlock, userEmailAlertsFile(name))
	return "", nil
}

// adminResetCode gives an admin a code to pass to someone who is locked out.
func adminResetCode(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Username string `json:"username"`
	}
	if fromAnotherSite(r) || json.NewDecoder(r.Body).Decode(&req) != nil {
		jsonError(w, "Invalid request", http.StatusBadRequest)
		return
	}
	admin := requestUser(r).Username
	user, exists := loadUsers().Users[req.Username]
	if !exists {
		jsonError(w, "User not found", http.StatusNotFound)
		return
	}
	if user.Role == "admin" { // One admin must not be able to become another.
		jsonError(w, "Admins reset their own password with their recovery code", http.StatusForbidden)
		return
	}
	code, hash := newRecoveryCode()
	expires := time.Now().Add(resetCodeLife)
	if err := changeUser(user, func(u *User) error {
		if !requestAccountValidUnsafe(r) { // The admin may have been removed meanwhile.
			return errAccountChanged
		}
		u.ResetHash, u.ResetExpires = hash, expires
		return nil
	}); err != nil {
		accountChangeFailed(w, err)
		return
	}
	log.Printf("Reset code for %s created by %s", user.Username, admin)
	replyJSON(w, map[string]interface{}{"username": user.Username, "code": code, "expires_at": expires})
}

func replyJSON(w http.ResponseWriter, value interface{}) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	json.NewEncoder(w).Encode(value)
}
