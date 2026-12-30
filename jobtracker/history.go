package main

import (
	"encoding/json"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

const (
	historyRetentionDays = 30
	maxHistoryEntries    = 500
	maxHistoryText       = 100
	maxOverviewEntries   = 50 // Per user in the admin's list.
	maxStoredResults     = 50 // Searches whose results can be opened again.
)

type SearchFilters struct {
	Category     string `json:"category,omitempty"`
	Level        string `json:"level,omitempty"`
	Cert         string `json:"certification,omitempty"`
	Sort         string `json:"sort,omitempty"`
	RemoteOnly   bool   `json:"remote_only,omitempty"`
	ShowExcluded bool   `json:"show_excluded,omitempty"`
	SalaryOnly   bool   `json:"salary_only,omitempty"`
	SearchText   string `json:"search_text,omitempty"`
	Source       string `json:"source,omitempty"`
	Place        string `json:"place,omitempty"`
	MinPay       string `json:"min_pay,omitempty"`
	ExcludeWords string `json:"exclude_words,omitempty"`
	MaxYears     string `json:"max_years,omitempty"`
	PostedDays   string `json:"posted_days,omitempty"`
	Clearance    string `json:"clearance,omitempty"`
	Visa         string `json:"visa,omitempty"`
	Skills       string `json:"skills,omitempty"`
}

func (f SearchFilters) shortened() SearchFilters {
	for _, text := range []*string{&f.Category, &f.Level, &f.Cert, &f.Sort, &f.SearchText, &f.Source, &f.Place, &f.MinPay, &f.ExcludeWords, &f.MaxYears, &f.PostedDays, &f.Clearance, &f.Visa} {
		*text = shorten(*text, maxHistoryText)
	}
	f.Skills = shortenSkills(f.Skills)
	return f
}

type SearchHistoryEntry struct {
	ID          string        `json:"id"`
	Timestamp   time.Time     `json:"timestamp"`
	Type        string        `json:"type"` // "filter" or "custom_search"
	Query       string        `json:"query,omitempty"`
	Filters     SearchFilters `json:"filters,omitempty"`
	ResultCount int           `json:"result_count"`
	ResultsFile string        `json:"results_file,omitempty"`
}

type UserHistory struct {
	Username string               `json:"username"`
	Entries  []SearchHistoryEntry `json:"entries"`
}

var historyMu sync.RWMutex

func historyDir() string {
	return filepath.Join(config.DataDir, "history")
}

func userHistoryFile(username string) string {
	return filepath.Join(historyDir(), username+".json")
}

func searchResultsDir() string {
	return filepath.Join(config.DataDir, "search_results")
}

func saveSearchResults(entryID string, results interface{}) string {
	filename := entryID + ".json"
	fp := filepath.Join(searchResultsDir(), filename)
	data, err := json.Marshal(results)
	if err != nil {
		log.Printf("Failed to marshal search results: %v", err)
		return ""
	}
	if err := writeStore(fp, data); err != nil {
		log.Printf("Failed to save search results: %v", err)
		return ""
	}
	return filename
}

func loadSearchResults(filename string) (json.RawMessage, error) {
	fp := filepath.Join(searchResultsDir(), filename)
	data, err := os.ReadFile(fp)
	if err != nil {
		return nil, err
	}
	if !json.Valid(data) {
		return nil, errStoreDamaged
	}
	return json.RawMessage(data), nil
}

func deleteSearchResults(filename string) {
	if filename == "" {
		return
	}
	fp := filepath.Join(searchResultsDir(), filename)
	os.Remove(fp)
}

func readHistoryUnsafe(username string) (*UserHistory, error) {
	hist := UserHistory{}
	if _, err := readStore(userHistoryFile(username), "entries", &hist); err != nil {
		return nil, err
	}
	hist.Username = username
	if hist.Entries == nil {
		hist.Entries = []SearchHistoryEntry{}
	}
	return &hist, nil
}

func saveUserHistoryUnsafe(hist *UserHistory) error {
	data, err := json.MarshalIndent(hist, "", "  ")
	if err != nil {
		return err
	}
	return writeStore(userHistoryFile(hist.Username), data)
}

func splitExpired(entries []SearchHistoryEntry) (current, expired []SearchHistoryEntry) {
	cutoff := time.Now().AddDate(0, 0, -historyRetentionDays)
	current = make([]SearchHistoryEntry, 0, len(entries))
	for _, e := range entries {
		if e.Timestamp.After(cutoff) {
			current = append(current, e)
		} else {
			expired = append(expired, e)
		}
	}
	return current, expired
}

// limitHistory drops the oldest entries, and the stored results of older searches.
func limitHistory(keep, drop []SearchHistoryEntry) ([]SearchHistoryEntry, []SearchHistoryEntry) {
	if extra := len(keep) - maxHistoryEntries; extra > 0 {
		drop = append(drop, keep[:extra]...)
		keep = keep[extra:]
	}
	stored := 0
	for i := len(keep) - 1; i >= 0; i-- {
		if keep[i].ResultsFile == "" {
			continue
		}
		if stored++; stored > maxStoredResults {
			drop = append(drop, keep[i])
			keep[i].ResultsFile = ""
		}
	}
	return keep, drop
}

// replaceHistoryUnsafe saves the kept entries first. Stored results are deleted
// only once nothing refers to them, so a failed save loses nothing.
func replaceHistoryUnsafe(username string, keep, drop []SearchHistoryEntry) error {
	if err := saveUserHistoryUnsafe(&UserHistory{Username: username, Entries: keep}); err != nil {
		return err
	}
	for _, e := range drop {
		deleteSearchResults(e.ResultsFile)
	}
	return nil
}

func addHistoryEntry(username string, entry SearchHistoryEntry) error {
	historyMu.Lock()
	defer historyMu.Unlock()
	hist, err := readHistoryUnsafe(username)
	if err != nil {
		return err
	}
	keep, drop := splitExpired(append(hist.Entries, entry))
	keep, drop = limitHistory(keep, drop)
	return replaceHistoryUnsafe(username, keep, drop)
}

// readHistory returns unexpired entries, newest first.
func readHistory(username string) ([]SearchHistoryEntry, error) {
	historyMu.RLock()
	defer historyMu.RUnlock()
	return currentHistoryUnsafe(username)
}

func currentHistoryUnsafe(username string) ([]SearchHistoryEntry, error) {
	hist, err := readHistoryUnsafe(username)
	if err != nil {
		return nil, err
	}
	valid, _ := splitExpired(hist.Entries)
	for i, j := 0, len(valid)-1; i < j; i, j = i+1, j-1 {
		valid[i], valid[j] = valid[j], valid[i]
	}
	return valid, nil
}

func clearUserHistory(username string) error {
	historyMu.Lock()
	defer historyMu.Unlock()
	hist, err := readHistoryUnsafe(username)
	if err != nil {
		return err
	}
	return replaceHistoryUnsafe(username, []SearchHistoryEntry{}, hist.Entries)
}

func historyUsersUnsafe() ([]string, error) {
	entries, err := os.ReadDir(historyDir())
	if os.IsNotExist(err) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var users []string
	for _, entry := range entries {
		name := entry.Name()
		if !entry.IsDir() && len(name) >= 6 && filepath.Ext(name) == ".json" {
			users = append(users, name[:len(name)-5])
		}
	}
	return users, nil
}

// readAllHistory returns recent history for every user (admin-only). A user whose file
// can't be read maps to nil, so one bad file neither hides nor blocks the others.
func readAllHistory() (map[string][]SearchHistoryEntry, error) {
	historyMu.RLock()
	defer historyMu.RUnlock()
	users, err := historyUsersUnsafe()
	if err != nil {
		return nil, err
	}
	result := make(map[string][]SearchHistoryEntry)
	for _, username := range users {
		valid, err := currentHistoryUnsafe(username)
		if err != nil {
			log.Printf("Storage error (search history): %v", err)
			result[username] = nil
		} else if len(valid) > 0 {
			if len(valid) > maxOverviewEntries {
				valid = append([]SearchHistoryEntry(nil), valid[:maxOverviewEntries]...)
			}
			result[username] = valid
		}
	}
	return result, nil
}

// runHistoryCleanup periodically prunes old entries
func runHistoryCleanup() {
	go func() {
		for {
			time.Sleep(6 * time.Hour)
			pruneAllHistory()
		}
	}()
}

func pruneAllHistory() {
	historyMu.Lock()
	defer historyMu.Unlock()
	users, err := historyUsersUnsafe()
	if err != nil {
		log.Printf("History cleanup skipped: %v", err)
		return
	}
	for _, username := range users {
		hist, err := readHistoryUnsafe(username)
		if err != nil {
			log.Printf("History cleanup skipped a file and left it unchanged: %v", err)
			continue
		}
		keep, drop := splitExpired(hist.Entries)
		if len(drop) == 0 {
			continue
		}
		if err := replaceHistoryUnsafe(username, keep, drop); err != nil {
			log.Printf("History cleanup failed for %s: %v", username, err)
		}
	}
}

func handleHistory(w http.ResponseWriter, r *http.Request) {
	username := r.Header.Get("X-Auth-User")

	switch r.Method {
	case http.MethodGet:
		stored := storageSpan(r.Context(), "read history")
		entries, err := readHistory(username)
		stored()
		if err != nil {
			storeError(w, "search history", err)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(map[string]interface{}{
			"username": username,
			"entries":  entries,
			"count":    len(entries),
		})

	case http.MethodPost:
		var req struct {
			Type        string        `json:"type"`
			Query       string        `json:"query"`
			Filters     SearchFilters `json:"filters"`
			ResultCount int           `json:"result_count"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			jsonError(w, "Invalid request", http.StatusBadRequest)
			return
		}
		if req.Type != "filter" && req.Type != "custom_search" {
			req.Type = "filter"
		}

		entry := SearchHistoryEntry{
			ID:          generateEntryID(),
			Timestamp:   time.Now(),
			Type:        req.Type,
			Query:       shorten(req.Query, maxHistoryText),
			Filters:     req.Filters.shortened(),
			ResultCount: req.ResultCount,
		}
		if !lockRequestAccount(w, r) {
			return
		}
		defer userStoreMu.RUnlock()
		if err := addHistoryEntry(username, entry); err != nil {
			storeError(w, "search history", err)
			return
		}

		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(map[string]interface{}{
			"success": true,
			"id":      entry.ID,
		})

	default:
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
	}
}

func handleClearHistory(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}
	username := r.Header.Get("X-Auth-User")
	if !lockRequestAccount(w, r) {
		return
	}
	defer userStoreMu.RUnlock()
	if err := clearUserHistory(username); err != nil {
		storeError(w, "search history", err)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(map[string]interface{}{
		"success": true,
		"message": "History cleared",
	})
}

func handleHistoryResults(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}
	username := r.Header.Get("X-Auth-User")
	entryID := strings.TrimPrefix(r.URL.Path, "/api/history/results/")
	if entryID == "" {
		jsonError(w, "Missing entry ID", http.StatusBadRequest)
		return
	}

	stored := storageSpan(r.Context(), "read history")
	entries, err := readHistory(username)
	stored()
	if err != nil {
		storeError(w, "search history", err)
		return
	}
	var found *SearchHistoryEntry
	for i := range entries {
		if entries[i].ID == entryID {
			found = &entries[i]
			break
		}
	}
	if found == nil {
		jsonError(w, "History entry not found", http.StatusNotFound)
		return
	}
	if found.ResultsFile == "" {
		jsonError(w, "No stored results for this entry", http.StatusNotFound)
		return
	}

	stored = storageSpan(r.Context(), "read search results")
	data, err := loadSearchResults(found.ResultsFile)
	stored()
	if os.IsNotExist(err) {
		jsonError(w, "Stored results not found; they may have expired", http.StatusNotFound)
		return
	}
	if err != nil {
		storeError(w, "stored results", err)
		return
	}

	// Results saved by older versions lack the pay and states the filters use.
	var results []TaggedJob
	if json.Unmarshal(data, &results) == nil {
		for i := range results {
			results[i].readFacts()
		}
		if updated, err := json.Marshal(results); err == nil {
			data = updated
		}
	}

	w.Header().Set("Content-Type", "application/json")
	w.Write([]byte(`{"entry":`))
	entryJSON, _ := json.Marshal(found)
	w.Write(entryJSON)
	w.Write([]byte(`,"results":`))
	w.Write(data)
	w.Write([]byte(`}`))
}

func handleAdminHistory(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}

	// Allow admin to query a specific user's history via ?user=username
	targetUser := r.URL.Query().Get("user")
	if targetUser != "" {
		stored := storageSpan(r.Context(), "read history")
		entries, err := readHistory(targetUser)
		stored()
		if err != nil {
			storeError(w, "search history", err)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(map[string]interface{}{
			"username": targetUser,
			"entries":  entries,
			"count":    len(entries),
		})
		return
	}

	stored := storageSpan(r.Context(), "read history")
	allHistory, err := readAllHistory()
	stored()
	if err != nil {
		storeError(w, "search history", err)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(allHistory)
}
