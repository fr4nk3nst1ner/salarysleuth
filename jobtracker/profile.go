package main

import (
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"sync"
	"time"
)

// Profile is what a visitor fills in to see which jobs fit them. The page does
// the comparing (page/profile.js), so nothing here ever leaves the account.
type Profile struct {
	Years      *int     `json:"years,omitempty"`
	Skills     []string `json:"skills,omitempty"`
	Clearance  string   `json:"clearance,omitempty"`  // "active" or "none"
	Permission string   `json:"permission,omitempty"` // "citizen", "resident" (green card) or "visa" (needs a sponsor)
	Places     []string `json:"places,omitempty"`
	Remote     bool     `json:"remote,omitempty"`
	Pay        int      `json:"pay,omitempty"` // At least, a year.
}

type storedProfile struct {
	AccountCreatedAt time.Time  `json:"account_created_at"` // A new account with an old name starts over.
	Profile          *Profile   `json:"profile"`
	Matches          []matchDay `json:"matches,omitempty"`
	Edited           bool       `json:"edited,omitempty"` // Since the last of them.
}

const (
	maxProfileSkills = 60
	maxProfilePlaces = 10
)

// Lock order: userStoreMu, then profilesMu.
var profilesMu sync.Mutex

func userProfileFile(username string) string {
	return filepath.Join(config.DataDir, "profiles", username+".json")
}

func readStoredProfileUnsafe(username string) (storedProfile, error) {
	created, exists := accountIdentityUnsafe(username)
	if !exists {
		return storedProfile{}, errNoEmailAccount
	}
	var stored storedProfile
	if _, err := readStore(userProfileFile(username), "profile", &stored); err != nil {
		return storedProfile{}, err
	}
	if !stored.AccountCreatedAt.Equal(created) {
		return storedProfile{AccountCreatedAt: created}, nil
	}
	return stored, nil
}

func writeProfileUnsafe(username string, stored storedProfile) error {
	data, err := json.MarshalIndent(stored, "", "  ")
	if err != nil {
		return err
	}
	return writeStore(userProfileFile(username), data)
}

// cleaned drops empty and repeated entries and shortens the rest.
func cleaned(list []string, limit int) (kept []string) {
	for _, text := range list {
		text = shorten(strings.Join(strings.Fields(strings.ReplaceAll(text, ",", " ")), " "), 60)
		if text != "" && len(kept) < limit && !slices.ContainsFunc(kept, func(k string) bool { return strings.EqualFold(k, text) }) {
			kept = append(kept, text)
		}
	}
	return kept
}

func (p *Profile) problem() string {
	switch {
	case p.Years != nil && (*p.Years < 0 || *p.Years > 60):
		return "Years of experience must be between 0 and 60"
	case p.Pay < 0 || p.Pay > 100_000_000:
		return "Write the pay as a yearly amount"
	case !slices.Contains([]string{"", "active", "none"}, p.Clearance), !slices.Contains([]string{"", "citizen", "resident", "visa"}, p.Permission):
		return "Unknown choice"
	}
	return ""
}

// handleProfile reads, saves and deletes the visitor's own profile.
func handleProfile(w http.ResponseWriter, r *http.Request) {
	username := requestUser(r).Username
	reply := func(stored storedProfile, err error) {
		if errors.Is(err, errNoEmailAccount) {
			jsonError(w, "Account no longer active", http.StatusUnauthorized)
			return
		}
		if err != nil {
			storeError(w, "profile", err)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("Cache-Control", "no-store")
		json.NewEncoder(w).Encode(map[string]any{"profile": stored.Profile, "matches": stored.Matches})
	}
	var profile *Profile
	switch r.Method {
	case http.MethodGet:
		userStoreMu.RLock()
		profilesMu.Lock()
		stored, err := readStoredProfileUnsafe(username)
		profilesMu.Unlock()
		userStoreMu.RUnlock()
		reply(stored, err)
		return
	case http.MethodPut:
		if err := json.NewDecoder(r.Body).Decode(&profile); err != nil || profile == nil {
			jsonError(w, "Invalid request", http.StatusBadRequest)
			return
		}
		if problem := profile.problem(); problem != "" {
			jsonError(w, problem, http.StatusBadRequest)
			return
		}
		profile.Skills, profile.Places = cleaned(profile.Skills, maxProfileSkills), cleanedPlaces(profile.Places)
	case http.MethodDelete:
	default:
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}
	if !lockRequestAccount(w, r) {
		return
	}
	defer userStoreMu.RUnlock()
	created, exists := accountIdentityUnsafe(username)
	if !exists {
		reply(storedProfile{}, errNoEmailAccount)
		return
	}
	profilesMu.Lock()
	defer profilesMu.Unlock()
	if profile == nil {
		err := os.Remove(userProfileFile(username))
		if os.IsNotExist(err) {
			err = nil
		}
		reply(storedProfile{}, err)
		return
	}
	// The daily counts stay. A file that can't be read is replaced, without them.
	stored, err := readStoredProfileUnsafe(username)
	if err != nil {
		stored = storedProfile{}
	}
	stored.Edited = stored.Edited || stored.Profile != nil && !reflect.DeepEqual(stored.Profile, profile)
	stored.AccountCreatedAt, stored.Profile = created, profile
	err = writeProfileUnsafe(username, stored)
	if err == nil {
		countUse(r, requestUser(r), countProfiles, "")
	}
	reply(stored, err)
}

// cleanedPlaces keeps the comma of "Austin, TX".
func cleanedPlaces(list []string) (kept []string) {
	for _, place := range list {
		place = shorten(strings.Join(strings.Fields(place), " "), 60)
		if place != "" && len(kept) < maxProfilePlaces && !slices.ContainsFunc(kept, func(k string) bool { return strings.EqualFold(k, place) }) {
			kept = append(kept, place)
		}
	}
	return kept
}
