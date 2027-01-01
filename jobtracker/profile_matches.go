package main

import (
	"encoding/json"
	"errors"
	"net/http"
	"time"
)

// matchDay is how many strong matches someone had on a day they visited. The page
// works it out (page/changes.js); only the numbers are kept, with the profile.
type matchDay struct {
	Day      string `json:"day"`
	Strong   int    `json:"strong"`
	Compared int    `json:"compared"`
	Rule     int    `json:"rule"`
	Changed  bool   `json:"changed,omitempty"` // Their details, or the rule, changed since the day before.
}

const maxMatchDays = 365

func (d matchDay) valid(now time.Time) bool {
	day, err := time.Parse(time.DateOnly, d.Day)
	// The visitor's own date is at most a day from UTC's.
	return err == nil && day.Sub(now.UTC()).Abs() < 48*time.Hour &&
		d.Strong >= 0 && d.Strong <= d.Compared && d.Compared <= 1_000_000 && d.Rule >= 0 && d.Rule <= 1000
}

// add keeps one count a day, the latest.
func (s *storedProfile) add(today matchDay) {
	today.Changed = s.Edited
	if n := len(s.Matches); n > 0 {
		last := s.Matches[n-1]
		if today.Day < last.Day { // Another device is a day ahead.
			return
		}
		today.Changed = today.Changed || last.Rule != today.Rule
		if today.Day == last.Day {
			today.Changed = today.Changed || last.Changed
			s.Matches = s.Matches[:n-1]
		}
	}
	s.Edited = false
	if len(s.Matches) == 0 {
		today.Changed = false // Nothing before it to differ from.
	}
	s.Matches = append(s.Matches, today)
	s.Matches = s.Matches[max(0, len(s.Matches)-maxMatchDays):]
}

// handleProfileMatches is POST /api/profile/matches: today's count.
func handleProfileMatches(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}
	var today matchDay
	if json.NewDecoder(http.MaxBytesReader(w, r.Body, 1024)).Decode(&today) != nil || !today.valid(time.Now()) {
		jsonError(w, "Invalid request", http.StatusBadRequest)
		return
	}
	username := requestUser(r).Username
	if !lockRequestAccount(w, r) {
		return
	}
	defer userStoreMu.RUnlock()
	profilesMu.Lock()
	defer profilesMu.Unlock()
	stored, err := readStoredProfileUnsafe(username)
	if errors.Is(err, errNoEmailAccount) {
		jsonError(w, "Account no longer active", http.StatusUnauthorized)
		return
	}
	if err == nil && stored.Profile == nil {
		jsonError(w, "No profile is saved", http.StatusNotFound)
		return
	}
	if err == nil {
		stored.add(today)
		err = writeProfileUnsafe(username, stored)
	}
	if err != nil {
		storeError(w, "profile", err)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	json.NewEncoder(w).Encode(map[string]any{"matches": stored.Matches})
}
