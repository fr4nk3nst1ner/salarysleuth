package main

import (
	"crypto/pbkdf2"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Passwords use PBKDF2-HMAC-SHA256. Accounts made before that have a hash of
// repeated SHA-256, which still works and is replaced at the next sign-in.
const (
	passwordScheme       = "pbkdf2-sha256"
	passwordIterations   = 600000
	oldPasswordHashLoops = 100000
)

type User struct {
	Username     string    `json:"username"`
	PasswordHash string    `json:"password_hash"`
	Role         string    `json:"role"`
	CreatedAt    time.Time `json:"created_at"`
	CreatedBy    string    `json:"created_by"`
}

type UserStoreData struct {
	Users map[string]User `json:"users"`
}

type RegistrationToken struct {
	Token     string    `json:"token"`
	Role      string    `json:"role"`
	CreatedBy string    `json:"created_by"`
	CreatedAt time.Time `json:"created_at"`
	ExpiresAt time.Time `json:"expires_at"`
	Used      bool      `json:"used"`
	UsedBy    string    `json:"used_by,omitempty"`
}

type TokenStoreData struct {
	Tokens map[string]RegistrationToken `json:"tokens"`
}

type Session struct {
	Username  string
	Role      string
	CreatedAt time.Time
	ExpiresAt time.Time
}

var (
	userStoreMu  sync.RWMutex
	tokenStoreMu sync.RWMutex
	sessionMu    sync.RWMutex
	sessions     = make(map[string]*Session)
)

const sessionMaxAge = 24 * time.Hour
const sessionCookieName = "session"

// --- Password hashing ---

func hashPassword(password string) (string, error) {
	salt := make([]byte, 32)
	if _, err := rand.Read(salt); err != nil {
		return "", err
	}
	key, err := pbkdf2.Key(sha256.New, password, salt, passwordIterations, sha256.Size)
	if err != nil {
		return "", err
	}
	return fmt.Sprintf("%s$%d$%x$%x", passwordScheme, passwordIterations, salt, key), nil
}

func verifyPassword(password, stored string) bool {
	parts := strings.Split(stored, "$")
	iterations := 0
	switch {
	case len(parts) == 4 && parts[0] == passwordScheme:
		n, err := strconv.Atoi(parts[1])
		if err != nil || n < 1 || n > 10*passwordIterations {
			return false
		}
		iterations, parts = n, parts[2:]
	case len(parts) != 2:
		return false
	}
	salt, err := hex.DecodeString(parts[0])
	if err != nil {
		return false
	}
	expected, err := hex.DecodeString(parts[1])
	if err != nil || len(expected) != sha256.Size {
		return false
	}
	var actual []byte
	if iterations == 0 {
		actual = oldPasswordKey(password, salt)
	} else if actual, err = pbkdf2.Key(sha256.New, password, salt, iterations, sha256.Size); err != nil {
		return false
	}
	return subtle.ConstantTimeCompare(expected, actual) == 1
}

func passwordNeedsUpgrade(stored string) bool {
	return !strings.HasPrefix(stored, fmt.Sprintf("%s$%d$", passwordScheme, passwordIterations))
}

func oldPasswordKey(password string, salt []byte) []byte {
	h := sha256.Sum256(append(append([]byte{}, salt...), password...))
	for i := 1; i < oldPasswordHashLoops; i++ {
		h = sha256.Sum256(h[:])
	}
	return h[:]
}

// Checked when an account doesn't exist, so the reply takes as long as for a
// real one and doesn't reveal which usernames exist.
var noAccountHash = fmt.Sprintf("%s$%d$%064x$%064x", passwordScheme, passwordIterations, 0, 0)

// --- User store ---

func userStoreFile() string { return filepath.Join(config.DataDir, "users.json") }

func loadUsers() *UserStoreData {
	userStoreMu.RLock()
	defer userStoreMu.RUnlock()
	return loadUsersUnsafe()
}

func loadUsersUnsafe() *UserStoreData {
	data, err := os.ReadFile(userStoreFile())
	if err != nil {
		return &UserStoreData{Users: make(map[string]User)}
	}
	var store UserStoreData
	if err := json.Unmarshal(data, &store); err != nil {
		return &UserStoreData{Users: make(map[string]User)}
	}
	if store.Users == nil {
		store.Users = make(map[string]User)
	}
	return &store
}

func saveUsersUnsafe(store *UserStoreData) error {
	data, err := json.MarshalIndent(store, "", "  ")
	if err != nil {
		return err
	}
	return writeStore(userStoreFile(), data)
}

// --- Token store ---

func tokenStoreFile() string { return filepath.Join(config.DataDir, "tokens.json") }

func readTokensUnsafe() (*TokenStoreData, error) {
	var store TokenStoreData
	if _, err := readStore(tokenStoreFile(), "tokens", &store); err != nil {
		return nil, err
	}
	if store.Tokens == nil {
		store.Tokens = make(map[string]RegistrationToken)
	}
	return &store, nil
}

func saveTokensUnsafe(store *TokenStoreData) error {
	data, err := json.MarshalIndent(store, "", "  ")
	if err != nil {
		return err
	}
	return writeStore(tokenStoreFile(), data)
}

// --- Session management ---

func createSession(username, role string) string {
	b := make([]byte, 32)
	rand.Read(b)
	token := base64.RawURLEncoding.EncodeToString(b)

	sessionMu.Lock()
	defer sessionMu.Unlock()
	sessions[token] = &Session{
		Username:  username,
		Role:      role,
		CreatedAt: time.Now(),
		ExpiresAt: time.Now().Add(sessionMaxAge),
	}
	return token
}

func getSession(token string) *Session {
	sessionMu.RLock()
	defer sessionMu.RUnlock()
	s, ok := sessions[token]
	if !ok || time.Now().After(s.ExpiresAt) {
		return nil
	}
	return s
}

func deleteSession(token string) {
	sessionMu.Lock()
	defer sessionMu.Unlock()
	delete(sessions, token)
}

func cleanExpiredSessions() {
	sessionMu.Lock()
	defer sessionMu.Unlock()
	now := time.Now()
	for k, s := range sessions {
		if now.After(s.ExpiresAt) {
			delete(sessions, k)
		}
	}
}

// --- Auth helpers ---

func isAuthEnabled() bool {
	return authenticationMode() != "open"
}

func authenticateRequest(r *http.Request) *User {
	// Match deletion's lock order so a session and its account are one snapshot.
	userStoreMu.RLock()
	defer userStoreMu.RUnlock()
	cookie, err := r.Cookie(sessionCookieName)
	if err == nil && cookie.Value != "" {
		sess := getSession(cookie.Value)
		if sess != nil {
			store := loadUsersUnsafe()
			if user, exists := store.Users[sess.Username]; exists {
				return &user
			}
		}
	}
	return nil
}

func isValidUsername(s string) bool {
	for _, c := range s {
		if !((c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9') || c == '_' || c == '-') {
			return false
		}
	}
	return true
}

// --- Middleware ---

func requireAuth(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if !authenticationAvailable(w) {
			return
		}
		if !isAuthEnabled() {
			r.Header.Set("X-Auth-User", "anonymous")
			r.Header.Set("X-Auth-Role", "admin")
			next(w, withRequestAccount(r, User{Username: "anonymous", Role: "admin"}))
			return
		}
		user := authenticateRequest(r)
		if user == nil {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusUnauthorized)
			json.NewEncoder(w).Encode(map[string]string{"error": "Authentication required"})
			return
		}
		r.Body = http.MaxBytesReader(w, r.Body, maxAuthenticatedBody)
		r.Header.Set("X-Auth-User", user.Username)
		r.Header.Set("X-Auth-Role", user.Role)
		next(w, withRequestAccount(r, *user))
	}
}

func requireAdmin(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if !authenticationAvailable(w) {
			return
		}
		if !isAuthEnabled() {
			r.Header.Set("X-Auth-User", "anonymous")
			r.Header.Set("X-Auth-Role", "admin")
			next(w, withRequestAccount(r, User{Username: "anonymous", Role: "admin"}))
			return
		}
		user := authenticateRequest(r)
		if user == nil {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusUnauthorized)
			json.NewEncoder(w).Encode(map[string]string{"error": "Authentication required"})
			return
		}
		if user.Role != "admin" {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusForbidden)
			json.NewEncoder(w).Encode(map[string]string{"error": "Admin access required"})
			return
		}
		r.Body = http.MaxBytesReader(w, r.Body, maxAuthenticatedBody)
		r.Header.Set("X-Auth-User", user.Username)
		r.Header.Set("X-Auth-Role", user.Role)
		next(w, withRequestAccount(r, *user))
	}
}

// --- Seed initial admin from env vars ---

func seedAdminUser() {
	userStoreMu.Lock()
	defer userStoreMu.Unlock()
	store, err := readUsersUnsafe()
	if err != nil {
		if !os.IsNotExist(err) {
			log.Print("Admin initialization refused: user storage unavailable")
			return
		}
		store = &UserStoreData{Users: make(map[string]User)}
	}
	if len(store.Users) > 0 {
		return
	}
	username := os.Getenv("WEB_USERNAME")
	password := os.Getenv("WEB_PASSWORD")
	if username == "" || password == "" {
		return
	}
	hash, err := hashPassword(password)
	if err != nil {
		log.Printf("Warning: failed to hash initial admin password: %v", err)
		return
	}
	store.Users[username] = User{
		Username:     username,
		PasswordHash: hash,
		Role:         "admin",
		CreatedAt:    time.Now(),
		CreatedBy:    "system",
	}
	if err := saveUsersUnsafe(store); err != nil {
		log.Printf("Warning: failed to save initial admin user: %v", err)
		return
	}
	log.Printf("Created initial admin user: %s", username)
}

func startSessionCleanup() {
	go func() {
		for {
			time.Sleep(15 * time.Minute)
			cleanExpiredSessions()
		}
	}()
}

// --- Handlers ---

func handleAuthCheck(w http.ResponseWriter, r *http.Request) {
	mode := authenticationMode()
	if mode == "setup" || mode == "unavailable" {
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(map[string]interface{}{"authenticated": false, "mode": mode})
		return
	}
	if !isAuthEnabled() {
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(map[string]interface{}{
			"authenticated": true,
			"username":      "anonymous",
			"role":          "admin",
		})
		return
	}
	user := authenticateRequest(r)
	if user == nil {
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(map[string]interface{}{
			"authenticated": false,
			"public_search": publicSearchEnabled(),
			"open_signup":   openSignupEnabled(),
		})
		return
	}
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(map[string]interface{}{
		"authenticated": true,
		"username":      user.Username,
		"role":          user.Role,
		"alerts":        !user.selfRegistered(),
		"email_alerts":  emailEnabled(),
	})
}

func handleLoginPage(w http.ResponseWriter, r *http.Request) {
	if !authenticationAvailable(w) {
		return
	}
	if user := authenticateRequest(r); user != nil {
		http.Redirect(w, r, "/", http.StatusFound)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Write([]byte(strings.Replace(loginPageHTML, "{{OPEN_SIGNUP}}", strconv.FormatBool(openSignupEnabled()), 1)))
}

// saveUpgradedPassword is best effort: the old hash still works. An alert being
// sent can hold the account lock for a while, so if it's busy, leave the upgrade
// for the next sign-in rather than make everyone wait.
func saveUpgradedPassword(user User, upgraded string) {
	if !userStoreMu.TryLock() {
		return
	}
	defer userStoreMu.Unlock()
	store, err := readUsersUnsafe()
	if err != nil {
		return
	}
	current, exists := store.Users[user.Username]
	if !exists || !current.CreatedAt.Equal(user.CreatedAt) || current.PasswordHash != user.PasswordHash {
		return
	}
	current.PasswordHash = upgraded
	store.Users[user.Username] = current
	if err := saveUsersUnsafe(store); err != nil {
		log.Printf("Could not save the upgraded password for %s: %v", user.Username, err)
	}
}

func handleLoginAPI(w http.ResponseWriter, r *http.Request) {
	if !authenticationAvailable(w) {
		return
	}
	if r.Method != http.MethodPost {
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}
	var req struct {
		Username string `json:"username"`
		Password string `json:"password"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096)).Decode(&req); err != nil {
		jsonError(w, "Invalid request", http.StatusBadRequest)
		return
	}
	req.Username = strings.TrimSpace(req.Username)
	if req.Username == "" || req.Password == "" {
		jsonError(w, "Username and password are required", http.StatusBadRequest)
		return
	}

	address := clientAddress(r)
	undo, wait := loginLimit.begin(address, req.Username, time.Now())
	if wait > 0 {
		minutes := int(wait/time.Minute) + 1
		log.Printf("Sign-in blocked: too many failed attempts (from %s)", address)
		w.Header().Set("Retry-After", strconv.Itoa(minutes*60))
		jsonError(w, fmt.Sprintf("Too many failed sign-ins. Try again in %d min.", minutes), http.StatusTooManyRequests)
		return
	}

	// Check the password without the account lock, since it is slow on purpose.
	userStoreMu.RLock()
	user, exists := loadUsersUnsafe().Users[req.Username]
	userStoreMu.RUnlock()
	stored := user.PasswordHash
	if !exists {
		stored = noAccountHash
	}
	select {
	case passwordChecks <- struct{}{}:
	case <-r.Context().Done():
		undo()
		return
	case <-time.After(passwordCheckWait):
		undo()
		jsonError(w, "Sign-in is busy. Try again in a moment.", http.StatusServiceUnavailable)
		return
	}
	valid := verifyPassword(req.Password, stored) && exists
	upgraded := ""
	if passwordNeedsUpgrade(stored) {
		if !valid { // Old hashes are quicker to check; don't let that show.
			verifyPassword(req.Password, noAccountHash)
		} else if hash, err := hashPassword(req.Password); err != nil {
			log.Printf("Could not upgrade the stored password for %s: %v", user.Username, err)
		} else {
			upgraded = hash
		}
	}
	<-passwordChecks

	if !valid {
		// Take no lock here: strangers must not be able to hold up other requests.
		// People sometimes type a password as the username, so log only real names.
		name := "unknown account"
		if exists {
			name = req.Username
		}
		log.Printf("Sign-in failed: %s (from %s)", name, address)
		jsonError(w, "Invalid username or password", http.StatusUnauthorized)
		return
	}
	if upgraded != "" {
		saveUpgradedPassword(user, upgraded)
	}

	// The account may have been deleted meanwhile. Holding the lock also keeps
	// deletion from missing the new session.
	userStoreMu.RLock()
	defer userStoreMu.RUnlock()
	current, stillThere := loadUsersUnsafe().Users[req.Username]
	if !stillThere || !current.CreatedAt.Equal(user.CreatedAt) {
		jsonError(w, "Invalid username or password", http.StatusUnauthorized)
		return
	}
	user = current
	loginLimit.remember(address, user.Username, time.Now())
	undo()

	token := createSession(user.Username, user.Role)
	http.SetCookie(w, &http.Cookie{
		Name:     sessionCookieName,
		Value:    token,
		Path:     "/",
		HttpOnly: true,
		Secure:   sentOverHTTPS(r),
		SameSite: http.SameSiteLaxMode,
		MaxAge:   int(sessionMaxAge.Seconds()),
	})

	log.Printf("User logged in: %s", user.Username)
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(map[string]interface{}{
		"success":  true,
		"username": user.Username,
		"role":     user.Role,
	})
}

func handleLogout(w http.ResponseWriter, r *http.Request) {
	cookie, err := r.Cookie(sessionCookieName)
	if err == nil {
		deleteSession(cookie.Value)
	}
	http.SetCookie(w, &http.Cookie{
		Name:     sessionCookieName,
		Value:    "",
		Path:     "/",
		HttpOnly: true,
		Secure:   sentOverHTTPS(r),
		SameSite: http.SameSiteLaxMode,
		MaxAge:   -1,
	})
	http.Redirect(w, r, "/", http.StatusFound)
}

var loginPageHTML = `<!DOCTYPE html>
<html lang="en">
<head>
	<meta charset="UTF-8">
	<meta name="viewport" content="width=device-width, initial-scale=1.0">
	<title>Sign In | SalarySleuth</title>
	<link rel="preconnect" href="https://fonts.googleapis.com">
	<link rel="preconnect" href="https://fonts.gstatic.com" crossorigin>
	<link href="https://fonts.googleapis.com/css2?family=JetBrains+Mono:wght@400;600;700&family=Inter:wght@400;500;600;700&display=swap" rel="stylesheet">
	<style>
		/* Gruvbox dark (https://github.com/morhetz/gruvbox), with less yellow: muted blue accents and more neutral text. */
		:root {
			color-scheme: dark;
			--bg-primary: #1d2021;
			--bg-secondary: #282828;
			--bg-card: #32302f;
			--accent-primary: #83a598;
			--accent-secondary: #5b8587;
			--accent-glow: rgba(131, 165, 152, 0.15);
			--text-primary: #e6dfd0;
			--text-secondary: #b9b0a2;
			--text-muted: #a69c8f;
			--border-color: #504945;
			--danger: #fb4934;
		}
		* { margin: 0; padding: 0; box-sizing: border-box; }
		body {
			font-family: 'Inter', sans-serif;
			background: var(--bg-primary);
			color: var(--text-primary);
			min-height: 100vh;
			display: flex;
			align-items: center;
			justify-content: center;
		}
		.login-container {
			width: 90%;
			max-width: 400px;
		}
		.logo {
			font-size: 1.75rem;
			letter-spacing: -0.03em;
			font-weight: 700;
			color: var(--accent-primary);
			text-align: center;
			margin-bottom: 0.5rem;
		}
		.logo span { color: var(--text-primary); }
		.tagline {
			color: var(--text-secondary);
			font-size: 0.9rem;
			text-align: center;
			margin-bottom: 2rem;
		}
		.login-card {
			background: var(--bg-secondary);
			border: 1px solid var(--border-color);
			border-radius: 14px;
			padding: 2rem;
		}
		.login-card h2 {
			font-size: 1.3rem;
			margin-bottom: 1.5rem;
			color: var(--text-primary);
		}
		.form-group {
			margin-bottom: 1.25rem;
		}
		.form-group label {
			display: block;
			font-size: 0.75rem;
			color: var(--text-muted);
			text-transform: uppercase;
			letter-spacing: 0.5px;
			margin-bottom: 0.4rem;
		}
		.form-group input {
			width: 100%;
			padding: 0.75rem 1rem;
			background: var(--bg-card);
			border: 1px solid var(--border-color);
			border-radius: 8px;
			color: var(--text-primary);
			font-size: 1rem;
			font-family: 'Inter', sans-serif;
			transition: border-color 0.2s;
		}
		.form-group input:focus {
			outline: none;
			border-color: var(--accent-primary);
			box-shadow: 0 0 0 3px var(--accent-glow);
		}
		.form-group input::placeholder { color: var(--text-muted); }
		.form-error {
			color: var(--danger);
			font-size: 0.85rem;
			margin-bottom: 1rem;
			padding: 0.6rem 0.8rem;
			background: rgba(251, 73, 52, 0.1);
			border-radius: 6px;
			display: none;
		}
		.btn-login {
			width: 100%;
			padding: 0.75rem;
			background: var(--accent-primary);
			color: var(--bg-primary);
			border: none;
			border-radius: 8px;
			font-size: 1rem;
			font-weight: 600;
			cursor: pointer;
			font-family: 'Inter', sans-serif;
			transition: all 0.2s;
		}
		.btn-login:hover { background: #96b5aa; }
		.btn-login:disabled { opacity: 0.6; cursor: not-allowed; transform: none; box-shadow: none; }
		.form-note { color: var(--text-muted); font-size: 0.8rem; line-height: 1.5; margin-bottom: 1rem; }
		.login-footer {
			margin-top: 1.5rem;
			text-align: center;
			font-size: 0.85rem;
			color: var(--text-muted);
		}
		.login-footer a {
			color: var(--accent-primary);
			text-decoration: none;
			cursor: pointer;
		}
		.login-footer a:hover { text-decoration: underline; }
		.register-link { margin-top: 1rem; }
	</style>
</head>
<body data-open-signup="{{OPEN_SIGNUP}}">
	<div class="login-container">
		<h1 class="logo">Salary<span>Sleuth</span></h1>
		<p class="tagline">Sign in to search any job, save listings, and set alerts</p>
		<div class="login-card" id="login-section">
			<h2>Sign In</h2>
			<div id="login-error" class="form-error"></div>
			<form onsubmit="return doLogin(event)">
				<div class="form-group">
					<label for="username">Username</label>
					<input type="text" id="username" name="username" placeholder="Enter your username" autocomplete="username" autofocus>
				</div>
				<div class="form-group">
					<label for="password">Password</label>
					<input type="password" id="password" name="password" placeholder="Enter your password" autocomplete="current-password">
				</div>
				<button type="submit" class="btn-login" id="login-btn">Sign In</button>
			</form>
			<div class="login-footer register-link">
				<span id="signup-prompt">Have a registration token?</span> <a href="#" onclick="return showRegSection()">Create an account</a>
			</div>
		</div>
		<div id="register-section" class="login-card" style="display:none">
			<h2>Create an account</h2>
			<div id="reg-error" class="form-error"></div>
			<form onsubmit="return doRegister(event)">
				<div class="form-group">
					<label for="reg-username">Username</label>
					<input type="text" id="reg-username" placeholder="Letters, numbers, _ or - (3+ chars)" autocomplete="username" maxlength="32">
				</div>
				<div class="form-group">
					<label for="reg-password">Password</label>
					<input type="password" id="reg-password" placeholder="Choose a password (8+ chars)" autocomplete="new-password">
				</div>
				<div class="form-group">
					<label for="reg-token" id="reg-token-label">Registration Token</label>
					<input type="text" id="reg-token" placeholder="Paste token from admin" autocomplete="off">
				</div>
				<p class="form-note">Keep your password somewhere safe. No email is asked for, so a lost password can't be reset.</p>
				<button type="submit" class="btn-login" id="reg-btn">Create Account</button>
			</form>
			<div class="login-footer register-link">
				<a href="#" onclick="return hideRegSection()">Back to sign in</a>
			</div>
		</div>
	</div>
	<script>
		if (document.body.dataset.openSignup === 'true') {
			document.getElementById('signup-prompt').textContent = 'New here?';
			document.getElementById('reg-token-label').textContent = 'Invitation token (optional)';
			document.getElementById('reg-token').placeholder = 'Only if an admin gave you one';
		}
		function doLogin(e) {
			e.preventDefault();
			var errEl = document.getElementById('login-error');
			var btn = document.getElementById('login-btn');
			errEl.style.display = 'none';
			btn.disabled = true;
			btn.textContent = 'Signing in...';
			fetch('/api/auth/login', {
				method: 'POST',
				headers: { 'Content-Type': 'application/json' },
				body: JSON.stringify({
					username: document.getElementById('username').value,
					password: document.getElementById('password').value
				})
			})
			.then(function(res) { return res.json().then(function(d) { return { ok: res.ok, data: d }; }); })
			.then(function(r) {
				if (r.ok && r.data.success) {
					window.location.href = '/';
				} else {
					errEl.textContent = r.data.error || 'Login failed';
					errEl.style.display = 'block';
					btn.disabled = false;
					btn.textContent = 'Sign In';
				}
			})
			.catch(function() {
				errEl.textContent = 'Connection error. Please try again.';
				errEl.style.display = 'block';
				btn.disabled = false;
				btn.textContent = 'Sign In';
			});
			return false;
		}
		function showRegSection() {
			document.getElementById('login-section').style.display = 'none';
			document.getElementById('register-section').style.display = 'block';
			document.getElementById('reg-username').focus();
			return false;
		}
		function hideRegSection() {
			document.getElementById('register-section').style.display = 'none';
			document.getElementById('login-section').style.display = 'block';
			return false;
		}
		function doRegister(e) {
			e.preventDefault();
			var errEl = document.getElementById('reg-error');
			var btn = document.getElementById('reg-btn');
			errEl.style.display = 'none';
			btn.disabled = true;
			fetch('/api/auth/register', {
				method: 'POST',
				headers: { 'Content-Type': 'application/json' },
				body: JSON.stringify({
					token: document.getElementById('reg-token').value.trim(),
					username: document.getElementById('reg-username').value.trim(),
					password: document.getElementById('reg-password').value
				})
			})
			.then(function(res) { return res.json().then(function(d) { return { ok: res.ok, data: d }; }); })
			.then(function(r) {
				btn.disabled = false;
				if (r.ok) {
					// If signing in fails, the sign-in form shows why and is ready to retry.
					hideRegSection();
					document.getElementById('username').value = r.data.username;
					document.getElementById('password').value = document.getElementById('reg-password').value;
					doLogin(e);
				} else {
					errEl.textContent = r.data.error || 'Registration failed';
					errEl.style.display = 'block';
				}
			})
			.catch(function() {
				btn.disabled = false;
				errEl.textContent = 'Connection error.';
				errEl.style.display = 'block';
			});
			return false;
		}
	</script>
</body>
</html>`

func handleRegister(w http.ResponseWriter, r *http.Request) {
	if !authenticationAvailable(w) {
		return
	}
	if r.Method != http.MethodPost {
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}
	var req struct {
		Token    string `json:"token"`
		Username string `json:"username"`
		Password string `json:"password"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096)).Decode(&req); err != nil {
		jsonError(w, "Invalid request body", http.StatusBadRequest)
		return
	}

	if fromAnotherSite(r) {
		jsonError(w, "Open this site to create an account", http.StatusForbidden)
		return
	}
	req.Username, req.Token = strings.TrimSpace(req.Username), strings.TrimSpace(req.Token)
	if req.Username == "" || req.Password == "" {
		jsonError(w, "Username and password are required", http.StatusBadRequest)
		return
	}
	invited := req.Token != ""
	if !invited && !openSignupEnabled() {
		jsonError(w, "A registration token is required", http.StatusBadRequest)
		return
	}
	if len(req.Username) < 3 || len(req.Username) > 32 {
		jsonError(w, "Username must be 3-32 characters", http.StatusBadRequest)
		return
	}
	if !isValidUsername(req.Username) || strings.EqualFold(req.Username, "anonymous") {
		jsonError(w, "Username may only contain letters, numbers, underscores, and hyphens", http.StatusBadRequest)
		return
	}
	if len(req.Password) < 8 || len(req.Password) > maxPasswordLength {
		jsonError(w, fmt.Sprintf("Password must be 8 to %d characters", maxPasswordLength), http.StatusBadRequest)
		return
	}

	// Refuse what can be refused before the slow password step, which runs
	// without locks so a sign-up can't hold up anyone else.
	undo := func() {}
	if invited {
		tokenStoreMu.RLock()
		ts, err := readTokensUnsafe()
		tokenStoreMu.RUnlock()
		if err != nil {
			storeError(w, "invitations", err)
			return
		}
		if !ts.Tokens[req.Token].usable(time.Now()) {
			jsonError(w, "Invalid or expired registration token", http.StatusBadRequest)
			return
		}
	} else {
		// Count tries first, so names can't be checked without limit.
		address := clientAddress(r)
		if _, wait, _ := publicUsage.take(time.Now(), signupAttemptRules(address)); wait > 0 {
			w.Header().Set("Retry-After", strconv.Itoa(int(wait/time.Second)+1))
			jsonError(w, fmt.Sprintf("Too many tries. Try again in %s.", waitText(wait)), http.StatusTooManyRequests)
			return
		}
		userStoreMu.RLock()
		us, err := readUsersUnsafe()
		userStoreMu.RUnlock()
		if err == nil {
			if message, status := signupRefusal(us, req.Username); message != "" {
				jsonError(w, message, status)
				return
			}
		}
		var wait time.Duration
		if undo, wait, _ = publicUsage.take(time.Now(), signupRules(address)); wait > 0 {
			log.Printf("Sign-up blocked: too many new accounts (from %s)", address)
			w.Header().Set("Retry-After", strconv.Itoa(int(wait/time.Second)+1))
			jsonError(w, signupBusyMessage, http.StatusTooManyRequests)
			return
		}
	}
	select {
	case passwordChecks <- struct{}{}:
	case <-r.Context().Done():
		undo()
		return
	case <-time.After(passwordCheckWait):
		undo()
		jsonError(w, "Sign-up is busy. Try again in a moment.", http.StatusServiceUnavailable)
		return
	}
	hash, err := hashPassword(req.Password)
	<-passwordChecks
	if err != nil {
		undo()
		jsonError(w, "Internal error", http.StatusInternalServerError)
		return
	}

	user := User{Username: req.Username, PasswordHash: hash, Role: "user", CreatedAt: time.Now(), CreatedBy: signupCreator}
	message, status := "", 0
	if invited {
		user, message, status = saveInvitedUser(user, req.Token)
	} else {
		message, status = saveNewUser(user, signupRefusal)
	}
	if message != "" {
		undo()
		jsonError(w, message, status)
		return
	}
	log.Printf("User registered: %s (role: %s, by: %s)", user.Username, user.Role, user.CreatedBy)
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(map[string]interface{}{
		"success":  true,
		"message":  fmt.Sprintf("Account '%s' created with %s role", user.Username, user.Role),
		"username": user.Username,
		"role":     user.Role,
	})
}

func (t RegistrationToken) usable(now time.Time) bool {
	return t.Token != "" && !t.Used && !now.After(t.ExpiresAt)
}

func usernameTaken(us *UserStoreData, username string) (string, int) {
	if _, exists := us.Users[username]; exists {
		return "Username already taken", http.StatusConflict
	}
	return "", 0
}

// signupRefusal also keeps strangers from imitating a name in other capitals,
// and from taking a deleted account's name to read the files it left behind.
func signupRefusal(us *UserStoreData, username string) (string, int) {
	if len(us.Users) >= maxAccounts {
		return signupBusyMessage, http.StatusServiceUnavailable
	}
	for name := range us.Users {
		if strings.EqualFold(name, username) {
			return "Username already taken", http.StatusConflict
		}
	}
	for _, file := range []string{userSavedJobsFile(username), userHistoryFile(username), userAlertFile(username), userEmailAlertsFile(username)} {
		if _, err := os.Lstat(file); !os.IsNotExist(err) {
			return "Username already taken", http.StatusConflict
		}
	}
	return "", 0
}

// lockAccountsForSignup never queues for the lock. An alert being sent can hold
// it for a while, and a queued writer would block everyone who comes after.
func lockAccountsForSignup() bool {
	for deadline := time.Now().Add(signupLockWait); !userStoreMu.TryLock(); {
		if time.Now().After(deadline) {
			return false
		}
		time.Sleep(20 * time.Millisecond)
	}
	return true
}

var signupLockWait = 5 * time.Second

func saveNewUser(user User, refusal func(*UserStoreData, string) (string, int)) (string, int) {
	if !lockAccountsForSignup() {
		return "Sign-up is busy. Try again in a moment.", http.StatusServiceUnavailable
	}
	defer userStoreMu.Unlock()
	us, err := readUsersUnsafe()
	if os.IsNotExist(err) && !user.selfRegistered() { // Open mode: the first invited account creates the file.
		us, err = &UserStoreData{Users: make(map[string]User)}, nil
	}
	if err != nil || (len(us.Users) == 0 && user.selfRegistered()) {
		return "User storage unavailable; restore users.json from backup before signing in", http.StatusServiceUnavailable
	}
	if message, status := refusal(us, user.Username); message != "" {
		return message, status
	}
	us.Users[user.Username] = user
	if err := saveUsersUnsafe(us); err != nil {
		return "Failed to create user", http.StatusInternalServerError
	}
	return "", 0
}

func saveInvitedUser(user User, token string) (User, string, int) {
	tokenStoreMu.Lock()
	defer tokenStoreMu.Unlock()
	ts, err := readTokensUnsafe()
	if err != nil {
		log.Printf("Storage error (invitations): %v", err)
		return user, "Cannot read invitations; nothing was changed", http.StatusInternalServerError
	}
	invitation := ts.Tokens[token]
	if !invitation.usable(time.Now()) {
		return user, "Invalid or expired registration token", http.StatusBadRequest
	}
	user.Role, user.CreatedBy = invitation.Role, "token:"+invitation.CreatedBy
	if message, status := saveNewUser(user, usernameTaken); message != "" {
		return user, message, status
	}
	invitation.Used, invitation.UsedBy = true, user.Username
	ts.Tokens[token] = invitation
	if err := saveTokensUnsafe(ts); err != nil {
		if removeErr := removeUser(user); removeErr != nil {
			log.Printf("Registration rollback failed; restore user storage from backup")
		}
		return user, "Failed to record invitation; contact administrator before retrying", http.StatusInternalServerError
	}
	return user, "", 0
}

func removeUser(user User) error {
	userStoreMu.Lock()
	defer userStoreMu.Unlock()
	us, err := readUsersUnsafe()
	if err != nil {
		return err
	}
	if current, exists := us.Users[user.Username]; !exists || !current.CreatedAt.Equal(user.CreatedAt) {
		return nil
	}
	delete(us.Users, user.Username)
	return saveUsersUnsafe(us)
}

func handleAdminTokens(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodGet:
		tokenStoreMu.RLock()
		store, err := readTokensUnsafe()
		tokenStoreMu.RUnlock()
		if err != nil {
			storeError(w, "invitations", err)
			return
		}
		type info struct {
			Token     string    `json:"token"`
			Role      string    `json:"role"`
			CreatedBy string    `json:"created_by"`
			CreatedAt time.Time `json:"created_at"`
			ExpiresAt time.Time `json:"expires_at"`
			Used      bool      `json:"used"`
			UsedBy    string    `json:"used_by,omitempty"`
			Expired   bool      `json:"expired"`
		}
		tokens := make([]info, 0)
		for _, t := range store.Tokens {
			tokens = append(tokens, info{
				Token: t.Token, Role: t.Role, CreatedBy: t.CreatedBy,
				CreatedAt: t.CreatedAt, ExpiresAt: t.ExpiresAt,
				Used: t.Used, UsedBy: t.UsedBy,
				Expired: time.Now().After(t.ExpiresAt),
			})
		}
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(tokens)

	case http.MethodPost:
		var req struct {
			Role      string `json:"role"`
			ExpiresIn int    `json:"expires_in_hours"`
		}
		json.NewDecoder(r.Body).Decode(&req)
		if req.Role != "admin" && req.Role != "user" {
			req.Role = "user"
		}
		if req.ExpiresIn <= 0 {
			req.ExpiresIn = 168
		}
		b := make([]byte, 18)
		rand.Read(b)
		tokenStr := base64.RawURLEncoding.EncodeToString(b)

		tokenStoreMu.Lock()
		defer tokenStoreMu.Unlock()
		if !lockRequestAccount(w, r) {
			return
		}
		defer userStoreMu.RUnlock()
		store, err := readTokensUnsafe()
		if err != nil {
			storeError(w, "invitations", err)
			return
		}
		store.Tokens[tokenStr] = RegistrationToken{
			Token: tokenStr, Role: req.Role,
			CreatedBy: r.Header.Get("X-Auth-User"),
			CreatedAt: time.Now(),
			ExpiresAt: time.Now().Add(time.Duration(req.ExpiresIn) * time.Hour),
		}
		if err := saveTokensUnsafe(store); err != nil {
			storeError(w, "invitations", err)
			return
		}

		log.Printf("Registration token created by %s (role: %s)", r.Header.Get("X-Auth-User"), req.Role)
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(map[string]interface{}{
			"token": tokenStr, "role": req.Role,
			"expires_at": store.Tokens[tokenStr].ExpiresAt,
		})

	case http.MethodDelete:
		var req struct {
			Token string `json:"token"`
		}
		json.NewDecoder(r.Body).Decode(&req)
		tokenStoreMu.Lock()
		defer tokenStoreMu.Unlock()
		if !lockRequestAccount(w, r) {
			return
		}
		defer userStoreMu.RUnlock()
		store, err := readTokensUnsafe()
		if err != nil {
			storeError(w, "invitations", err)
			return
		}
		if _, exists := store.Tokens[req.Token]; !exists {
			jsonError(w, "Token not found", http.StatusNotFound)
			return
		}
		delete(store.Tokens, req.Token)
		if err := saveTokensUnsafe(store); err != nil {
			storeError(w, "invitations", err)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(map[string]string{"success": "Token deleted"})

	default:
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
	}
}

func handleAdminUsers(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodGet:
		store := loadUsers()
		type info struct {
			Username  string    `json:"username"`
			Role      string    `json:"role"`
			CreatedAt time.Time `json:"created_at"`
			CreatedBy string    `json:"created_by"`
		}
		users := make([]info, 0)
		for _, u := range store.Users {
			users = append(users, info{
				Username: u.Username, Role: u.Role,
				CreatedAt: u.CreatedAt, CreatedBy: u.CreatedBy,
			})
		}
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(users)

	case http.MethodDelete:
		var req struct {
			Username string `json:"username"`
		}
		json.NewDecoder(r.Body).Decode(&req)

		currentUser := r.Header.Get("X-Auth-User")
		if req.Username == currentUser {
			jsonError(w, "Cannot delete your own account", http.StatusBadRequest)
			return
		}

		userStoreMu.Lock()
		defer userStoreMu.Unlock()
		store := loadUsersUnsafe()
		target, exists := store.Users[req.Username]
		if !requestAccountValidUnsafe(r) {
			jsonError(w, "Account no longer active", http.StatusUnauthorized)
			return
		}
		if !exists {
			jsonError(w, "User not found", http.StatusNotFound)
			return
		}
		if target.Role == "admin" {
			adminCount := 0
			for _, u := range store.Users {
				if u.Role == "admin" {
					adminCount++
				}
			}
			if adminCount <= 1 {
				jsonError(w, "Cannot delete the last admin user", http.StatusBadRequest)
				return
			}
		}
		delete(store.Users, req.Username)
		if err := saveUsersUnsafe(store); err != nil {
			jsonError(w, "Failed to delete user", http.StatusInternalServerError)
			return
		}
		searches.revokeOwner(req.Username)
		sessionMu.Lock()
		for token, session := range sessions {
			if session.Username == req.Username {
				delete(sessions, token)
			}
		}
		sessionMu.Unlock()
		alertsMu.Lock()
		err := os.Remove(userAlertFile(req.Username))
		alertsMu.Unlock()
		emailAlertsMu.Lock()
		if emailErr := os.Remove(userEmailAlertsFile(req.Username)); emailErr != nil && !os.IsNotExist(emailErr) {
			err = emailErr
		}
		emailAlertsMu.Unlock()
		if err != nil && !os.IsNotExist(err) {
			jsonError(w, "User deleted; alert file cleanup failed", http.StatusInternalServerError)
			return
		}

		log.Printf("User %s deleted by %s", req.Username, currentUser)
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(map[string]string{"success": fmt.Sprintf("User '%s' deleted", req.Username)})

	default:
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
	}
}

func jsonError(w http.ResponseWriter, msg string, status int) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	json.NewEncoder(w).Encode(map[string]string{"error": msg})
}
