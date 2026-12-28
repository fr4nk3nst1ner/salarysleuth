package main

import (
	"context"
	"fmt"
	"net/http"
	"os"
	"time"
)

type requestAccountKey struct{}

// This value comes from authentication, never from caller-controlled headers.
// Keep it across body decoding, without locking account storage on a slow body.
func withRequestAccount(r *http.Request, user User) *http.Request {
	return r.WithContext(context.WithValue(r.Context(), requestAccountKey{}, user))
}

// Call under userStoreMu, after decoding and before starting owned work.
func requestAccountValidUnsafe(r *http.Request) bool {
	user, ok := r.Context().Value(requestAccountKey{}).(User)
	identity, exists := accountIdentityUnsafe(user.Username)
	return ok && exists && user.Username == r.Header.Get("X-Auth-User") && identity.Equal(user.CreatedAt)
}

// On success the caller must release userStoreMu.RUnlock after its operation.
func lockRequestAccount(w http.ResponseWriter, r *http.Request) bool {
	userStoreMu.RLock()
	if !requestAccountValidUnsafe(r) {
		userStoreMu.RUnlock()
		jsonError(w, "Account no longer active", http.StatusUnauthorized)
		return false
	}
	return true
}

func loadRequestAlerts(w http.ResponseWriter, r *http.Request) (UserAlertConfig, bool) {
	cfg := loadUserAlerts(r.Header.Get("X-Auth-User"))
	user, ok := r.Context().Value(requestAccountKey{}).(User)
	if !ok || !cfg.ownerValid || user.Username != r.Header.Get("X-Auth-User") || !cfg.ownerCreatedAt.Equal(user.CreatedAt) {
		jsonError(w, "Account no longer active", http.StatusUnauthorized)
		return UserAlertConfig{}, false
	}
	return cfg, true
}

// Call under userStoreMu. Creation time distinguishes a recreated username.
func accountIdentityUnsafe(username string) (time.Time, bool) {
	store, err := readUsersUnsafe()
	if err == nil {
		if user, ok := store.Users[username]; ok {
			return user.CreatedAt, true
		}
	}
	if username == "anonymous" && os.Getenv("WEB_OPEN_MODE") == "true" && (os.IsNotExist(err) || (err == nil && len(store.Users) == 0)) {
		return time.Time{}, true
	}
	return time.Time{}, false
}

func alertOwnerValidUnsafe(username string, cfg UserAlertConfig) bool {
	id, exists := accountIdentityUnsafe(username)
	return exists && (!cfg.ownerBound || (cfg.ownerValid && id.Equal(cfg.ownerCreatedAt)))
}

func bindAlertOwnerUnsafe(username string, cfg *UserAlertConfig) {
	cfg.ownerCreatedAt, cfg.ownerValid = accountIdentityUnsafe(username)
	cfg.ownerBound = true
}

func withAlertOwner(username string, cfg UserAlertConfig, action func() error) error {
	// Deletion waits for an already-issued send/write. No send can begin after
	// deletion acknowledges, and stale snapshots cannot cross account recreation.
	userStoreMu.RLock()
	defer userStoreMu.RUnlock()
	if !alertOwnerValidUnsafe(username, cfg) {
		return fmt.Errorf("account no longer active")
	}
	return action()
}

func sendOwnedTelegramNotification(username string, cfg UserAlertConfig, text string) error {
	return withAlertOwner(username, cfg, func() error { return sendUserTelegramNotification(cfg.Telegram, text) })
}

func sendOwnedTelegramJobAlert(username string, cfg UserAlertConfig, name string, jobs []Job) error {
	return sendUserTelegramJobAlert(cfg.Telegram, name, jobs, func(_ TelegramAlertConfig, text string) error {
		return sendOwnedTelegramNotification(username, cfg, text)
	})
}
