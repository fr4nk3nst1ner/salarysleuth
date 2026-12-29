package main

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"sync"
	"time"
)

// RefreshState tracks when jobs were last manually refreshed
type RefreshState struct {
	LastRefresh   time.Time `json:"last_refresh"`
	LastAttempt   time.Time `json:"last_attempt,omitempty"`
	Status        string    `json:"status,omitempty"`
	SourceSummary string    `json:"source_summary,omitempty"`
	Message       string    `json:"message,omitempty"`
}

var (
	refreshMutex      sync.Mutex
	isRefreshing      bool
	refreshStateFile  string
	lastRefreshResult *RefreshState
)

func getRefreshStateFile() string {
	if refreshStateFile == "" {
		refreshStateFile = filepath.Join(config.DataDir, "last_refresh.json")
	}
	return refreshStateFile
}

func loadRefreshState() RefreshState {
	data, err := os.ReadFile(getRefreshStateFile())
	if err != nil {
		return RefreshState{}
	}
	var state RefreshState
	json.Unmarshal(data, &state)
	return state
}

func saveRefreshState(state RefreshState) error {
	data, err := json.MarshalIndent(state, "", "  ")
	if err != nil {
		return err
	}
	return writeStore(getRefreshStateFile(), data)
}

func canRefreshToday() bool {
	state := loadRefreshState()
	if state.LastRefresh.IsZero() {
		return true
	}
	now := time.Now()
	lastRefresh := state.LastRefresh
	return now.Year() != lastRefresh.Year() ||
		now.YearDay() != lastRefresh.YearDay()
}

func getNextRefreshTime() time.Time {
	state := loadRefreshState()
	if state.LastRefresh.IsZero() {
		return time.Time{}
	}
	nextDay := state.LastRefresh.AddDate(0, 0, 1)
	return time.Date(nextDay.Year(), nextDay.Month(), nextDay.Day(), 0, 0, 0, 0, state.LastRefresh.Location())
}

// handleAdminSources reports how the last scan of each job site went.
func handleAdminSources(w http.ResponseWriter, r *http.Request) {
	stored := storageSpan(r.Context(), "read saved scan")
	store, err := readJobStore()
	stored()
	if err != nil {
		jsonError(w, "Saved jobs unavailable; restore jobs.json before refreshing", http.StatusServiceUnavailable)
		return
	}
	if store.Sources == nil {
		store.Sources = map[string]SourceHealth{}
	}
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(store.Sources)
}

func handleRefreshStatus(w http.ResponseWriter, r *http.Request) {
	refreshMutex.Lock()
	currentlyRefreshing := isRefreshing
	state := loadRefreshState()
	if lastRefreshResult != nil {
		state = *lastRefreshResult
	}
	refreshMutex.Unlock()

	canRefresh := canRefreshToday()
	nextRefresh := getNextRefreshTime()

	response := struct {
		Status        string    `json:"status"`
		SourceSummary string    `json:"source_summary"`
		CanRefresh    bool      `json:"can_refresh"`
		IsRefreshing  bool      `json:"is_refreshing"`
		LastRefresh   time.Time `json:"last_refresh,omitempty"`
		NextRefresh   time.Time `json:"next_refresh,omitempty"`
		Message       string    `json:"message"`
	}{
		Status:        state.Status,
		SourceSummary: state.SourceSummary,
		CanRefresh:    canRefresh && !currentlyRefreshing,
		IsRefreshing:  currentlyRefreshing,
		LastRefresh:   state.LastRefresh,
		NextRefresh:   nextRefresh,
	}

	if currentlyRefreshing {
		response.Status = "running"
		response.Message = "A refresh is currently in progress..."
	} else if state.Message != "" {
		response.Message = state.Message
	} else if !canRefresh {
		response.Message = fmt.Sprintf("Jobs have already been updated today. Next refresh available after midnight.")
	} else {
		response.Message = "Ready to refresh"
	}
	if user := authenticateRequest(r); isAuthEnabled() && (user == nil || user.Role != "admin") {
		response.SourceSummary = "" // This endpoint is public; source details are for admins.
	}

	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(response)
}

func handleRefresh(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}
	refreshMutex.Lock()
	if isRefreshing {
		refreshMutex.Unlock()
		jsonError(w, "A refresh is already in progress", http.StatusConflict)
		return
	}
	if !canRefreshToday() {
		refreshMutex.Unlock()
		jsonError(w, "Jobs have already been updated today", http.StatusTooManyRequests)
		return
	}
	isRefreshing = true
	lastRefreshResult = nil
	refreshMutex.Unlock()
	go func() {
		defer func() { refreshMutex.Lock(); isRefreshing = false; refreshMutex.Unlock() }()
		newJobs, store, err := refreshJobs(context.Background())
		log.Print(sourceSummary(store))
		if len(newJobs) > 0 {
			notifySubscribedUsers("Default OffSec Refresh", newJobs)
		}
		completeRefresh(store, err)
	}()
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(map[string]interface{}{"success": true, "message": "Refresh started; source health will show failed or stale sources separately from no jobs."})
}

func completeRefresh(store JobStore, scanErr error) {
	state := loadRefreshState()
	state.LastAttempt = time.Now()
	state.SourceSummary = sourceSummary(store)
	state.Status = scanStatus(store.Sources, 0)
	if scanErr == nil {
		state.Status = "success"
		state.LastRefresh = state.LastAttempt
		state.Message = "Refresh complete; jobs have been updated."
	} else {
		log.Print(scanErr)
		if state.Status == "success" || state.Status == "unknown" {
			state.Status = "failed"
		}
		state.Message = "Refresh " + state.Status + "; saved jobs from incomplete sources were retained."
	}
	if err := saveRefreshState(state); err != nil {
		log.Print(err)
		state.Status = "failed"
		state.Message = "Refresh status could not be saved. Check storage before retrying."
	}
	refreshMutex.Lock()
	lastRefreshResult = &state
	refreshMutex.Unlock()
}
