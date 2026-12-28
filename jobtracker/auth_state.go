package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"os"
)

// Reading damaged storage must never be interpreted as an empty installation.
func readUsersUnsafe() (*UserStoreData, error) {
	data, err := os.ReadFile(userStoreFile())
	if err != nil {
		return nil, err
	}
	return decodeUsers(data)
}

func decodeUsers(data []byte) (*UserStoreData, error) {
	var store UserStoreData
	if err := json.Unmarshal(data, &store); err != nil {
		return nil, fmt.Errorf("invalid user storage")
	}
	if store.Users == nil {
		return nil, fmt.Errorf("invalid user storage")
	}
	for name, user := range store.Users {
		if name == "" || user.Username != name || (user.Role != "admin" && user.Role != "user") || user.PasswordHash == "" {
			return nil, fmt.Errorf("invalid user record")
		}
	}
	return &store, nil
}

func authenticationMode() string {
	userStoreMu.RLock()
	defer userStoreMu.RUnlock()
	store, err := readUsersUnsafe()
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return "unavailable"
	}
	if err == nil && len(store.Users) > 0 {
		return "login"
	}
	if os.Getenv("WEB_OPEN_MODE") == "true" {
		return "open"
	}
	return "setup"
}

func authenticationAvailable(w http.ResponseWriter) bool {
	switch authenticationMode() {
	case "setup":
		jsonError(w, "Setup required: set WEB_USERNAME and WEB_PASSWORD and restart the tracker", http.StatusServiceUnavailable)
		return false
	case "unavailable":
		jsonError(w, "User storage unavailable; restore users.json from backup before signing in", http.StatusServiceUnavailable)
		return false
	}
	return true
}

func webListenAddress() string {
	host := os.Getenv("WEB_BIND_HOST")
	if host == "" && authenticationMode() != "login" {
		host = "127.0.0.1"
	}
	return net.JoinHostPort(host, fmt.Sprint(config.WebPort))
}
