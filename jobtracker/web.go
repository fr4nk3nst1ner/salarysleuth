package main

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strings"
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

func startWebServer() {
	seedAdminUser()
	startSessionCleanup()
	ensureAlertsDir()
	runHistoryCleanup()
	startScheduler()
	startEmailAlerts()
	go readPayInBackground(payPause())

	// Public endpoints
	http.HandleFunc("/health", handleHealth)
	http.HandleFunc("/", handleIndex)
	http.HandleFunc("/api/refresh/status", handleRefreshStatus)
	http.HandleFunc("/api/auth/register", handleRegister)
	http.HandleFunc("/api/auth/check", handleAuthCheck)
	http.HandleFunc("/login", handleLoginPage)
	http.HandleFunc("/api/auth/login", handleLoginAPI)
	http.HandleFunc("/logout", handleLogout)

	// Authenticated endpoints (any role)
	http.HandleFunc("/api/jobs", requireAuth(handleAPIJobs))
	http.HandleFunc("/api/search", allowGuest(handleCustomSearch))
	http.HandleFunc("/api/search/status", allowGuest(handleSearchStatus))
	http.HandleFunc("/api/search/cancel", allowGuest(handleCancelSearch))
	http.HandleFunc("/api/history", requireAuth(limitWrites(handleHistory)))
	http.HandleFunc("/api/history/results/", requireAuth(handleHistoryResults))
	http.HandleFunc("/api/history/clear", requireAuth(handleClearHistory))
	http.HandleFunc("/api/saved", requireAuth(limitWrites(handleSavedJobs)))
	http.HandleFunc("/api/alerts/email", requireAuth(limitWrites(handleEmailAlerts)))
	http.HandleFunc("/email/stop", handleStopEmail)
	http.HandleFunc("/api/alerts/config", requireInvited(handleAlertsConfig))
	http.HandleFunc("/api/alerts/telegram/test", requireInvited(handleTestTelegram))
	http.HandleFunc("/api/alerts/schedules", requireInvited(handleSchedules))
	http.HandleFunc("/api/alerts/schedules/delete", requireInvited(handleDeleteSchedule))

	// Admin-only endpoints
	http.HandleFunc("/api/refresh", requireAdmin(handleRefresh))
	http.HandleFunc("/api/admin/tokens", requireAdmin(handleAdminTokens))
	http.HandleFunc("/api/admin/users", requireAdmin(handleAdminUsers))
	http.HandleFunc("/api/admin/sources", requireAdmin(handleAdminSources))
	http.HandleFunc("/api/admin/history", requireAdmin(handleAdminHistory))

	addr := webListenAddress()

	if mode := authenticationMode(); mode == "setup" || mode == "unavailable" {
		log.Printf("Tracker access is %s: set WEB_USERNAME/WEB_PASSWORD for first setup or restore damaged users.json; listening at %s", mode, addr)
	} else if isAuthEnabled() {
		log.Printf("Web server listening at %s", addr)
		log.Printf("  Main page: Public (read-only)")
		log.Printf("  New searches: open to visitors: %t; sign-up without an invitation: %t", publicSearchEnabled(), openSignupEnabled())
		log.Printf("  Refresh/Admin: Admin users only")
	} else {
		log.Printf("Web server listening at %s (explicit WEB_OPEN_MODE; all features available without login)", addr)
	}

	log.Fatal(newServer(addr, traceRequests(http.DefaultServeMux)).ListenAndServe())
}

func handleHealth(w http.ResponseWriter, r *http.Request) {
	w.WriteHeader(http.StatusOK)
	w.Write([]byte("OK"))
}

// sanitizeConfigForPublic removes sensitive filtering logic from config
// Only returns display names and structure needed for the frontend
func sanitizeConfigForPublic(cfg *AppConfig) map[string]interface{} {
	if cfg == nil {
		cfg = getDefaultConfig()
	}
	sanitized := make(map[string]interface{})

	// Only include filter display information, not the actual keywords/logic
	filters := make(map[string]interface{})

	if cfg.Filters.Categories != nil {
		categories := make(map[string]interface{})
		for id, cat := range cfg.Filters.Categories {
			categories[id] = map[string]string{
				"DisplayName": cat.DisplayName,
			}
		}
		filters["Categories"] = categories
	}

	if cfg.Filters.Levels != nil {
		levels := make(map[string]interface{})
		for id, level := range cfg.Filters.Levels {
			levels[id] = map[string]string{
				"DisplayName": level.DisplayName,
			}
		}
		filters["Levels"] = levels
	}

	if cfg.Filters.Certifications != nil {
		certs := make(map[string]interface{})
		for id, cert := range cfg.Filters.Certifications {
			certs[id] = map[string]string{
				"DisplayName": cert.DisplayName,
			}
		}
		filters["Certifications"] = certs
	}

	sanitized["Filters"] = filters

	// Include display settings (safe to expose)
	sanitized["Display"] = cfg.Display

	return sanitized
}

func handleAPIJobs(w http.ResponseWriter, r *http.Request) {
	stored := storageSpan(r.Context(), "read saved scan")
	store, err := readJobStore()
	stored()
	if err != nil {
		http.Error(w, "Saved jobs unavailable; restore jobs.json before refreshing", http.StatusServiceUnavailable)
		return
	}
	cfg, err := LoadConfig()
	if err != nil {
		http.Error(w, "Configuration invalid; check config.yaml", http.StatusServiceUnavailable)
		return
	}

	// Tag all jobs
	taggedJobs := dropRepeats(TagJobs(store.Jobs, cfg))

	// Sanitize config to only include display information
	sanitizedConfig := sanitizeConfigForPublic(cfg)

	response := struct {
		LastUpdated time.Time              `json:"last_updated"`
		Jobs        []TaggedJob            `json:"jobs"`
		Config      map[string]interface{} `json:"config"`
	}{
		LastUpdated: store.LastUpdated,
		Jobs:        taggedJobs,
		Config:      sanitizedConfig,
	}

	w.Header().Set("Content-Type", "application/json")
	// Remove wildcard CORS for better security
	// If you need CORS, set specific domain: w.Header().Set("Access-Control-Allow-Origin", "https://yourdomain.com")
	json.NewEncoder(w).Encode(response)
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

func generateEntryID() string {
	b := make([]byte, 8)
	rand.Read(b)
	return hex.EncodeToString(b)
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

func handleSavedJobs(w http.ResponseWriter, r *http.Request) {
	username := r.Header.Get("X-Auth-User")

	switch r.Method {
	case http.MethodGet:
		stored := storageSpan(r.Context(), "read saved jobs")
		jobs, err := readSavedJobs(username)
		stored()
		if err != nil {
			storeError(w, "saved jobs", err)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(map[string]interface{}{
			"jobs":  jobs,
			"count": len(jobs),
		})

	case http.MethodPost:
		var req SavedJob
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			jsonError(w, "Invalid request", http.StatusBadRequest)
			return
		}
		if req.JobID == "" {
			jsonError(w, "job_id is required", http.StatusBadRequest)
			return
		}
		if len(req.JobID) > maxSavedID || len(req.URL) > maxSavedURL {
			jsonError(w, "This job's link is too long to save", http.StatusBadRequest)
			return
		}
		req = req.shortened()
		req.SavedAt, req.Stage, req.StageAt = time.Now(), "", nil
		if !lockRequestAccount(w, r) {
			return
		}
		defer userStoreMu.RUnlock()
		added, err := addSavedJob(username, req)
		if err == errTooManySavedJobs {
			jsonError(w, err.Error(), http.StatusConflict)
			return
		}
		if err != nil {
			storeError(w, "saved jobs", err)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		if !added {
			json.NewEncoder(w).Encode(map[string]interface{}{
				"success":       true,
				"already_saved": true,
				"message":       "Job was already saved",
			})
		} else {
			json.NewEncoder(w).Encode(map[string]interface{}{
				"success": true,
				"message": "Job saved",
			})
		}

	case http.MethodPatch:
		var req struct {
			JobID string  `json:"job_id"`
			Stage *string `json:"stage"`
			Note  *string `json:"note"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			jsonError(w, "Invalid request", http.StatusBadRequest)
			return
		}
		if req.Stage != nil && *req.Stage != "" && !applicationStages[*req.Stage] {
			jsonError(w, "Unknown stage", http.StatusBadRequest)
			return
		}
		if !lockRequestAccount(w, r) {
			return
		}
		defer userStoreMu.RUnlock()
		job, found, err := updateSavedJob(username, req.JobID, req.Stage, req.Note)
		if err == errTooManySavedJobs {
			jsonError(w, "Your saved list is full. Shorten some notes or remove some jobs first.", http.StatusConflict)
			return
		}
		if err != nil {
			storeError(w, "saved jobs", err)
			return
		}
		if !found {
			jsonError(w, "Job not found in saved list", http.StatusNotFound)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(job)

	case http.MethodDelete:
		var req struct {
			JobID string `json:"job_id"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			jsonError(w, "Invalid request", http.StatusBadRequest)
			return
		}
		if !lockRequestAccount(w, r) {
			return
		}
		defer userStoreMu.RUnlock()
		removed, err := removeSavedJob(username, req.JobID)
		if err != nil {
			storeError(w, "saved jobs", err)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		if removed {
			json.NewEncoder(w).Encode(map[string]interface{}{
				"success": true,
				"message": "Job removed from saved list",
			})
		} else {
			json.NewEncoder(w).Encode(map[string]interface{}{
				"success": false,
				"message": "Job not found in saved list",
			})
		}

	default:
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
	}
}

func handleAlertsConfig(w http.ResponseWriter, r *http.Request) {
	username := r.Header.Get("X-Auth-User")
	w.Header().Set("Content-Type", "application/json")

	if r.Method == http.MethodGet {
		cfg, ok := loadRequestAlerts(w, r)
		if !ok {
			return
		}
		safe := map[string]interface{}{
			"telegram": map[string]interface{}{
				"enabled":    cfg.Telegram.Enabled,
				"has_token":  cfg.Telegram.BotToken != "",
				"has_chatid": cfg.Telegram.ChatID != "",
				"verified":   cfg.Telegram.Verified,
			},
			"schedules": cfg.Schedules,
		}
		json.NewEncoder(w).Encode(safe)
		return
	}

	if r.Method == http.MethodPost {
		var req struct {
			BotToken string `json:"bot_token"`
			ChatID   string `json:"chat_id"`
			Enabled  bool   `json:"enabled"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			http.Error(w, "Invalid request", http.StatusBadRequest)
			return
		}

		cfg, ok := loadRequestAlerts(w, r)
		if !ok {
			return
		}
		_, err := mutateUserAlerts(username, cfg, alertEdit{telegram: true}, func(current *UserAlertConfig) error {
			if req.BotToken != "" {
				current.Telegram.BotToken = req.BotToken
			}
			if req.ChatID != "" {
				current.Telegram.ChatID = req.ChatID
			}
			current.Telegram.Enabled = req.Enabled
			current.Telegram.Verified = false
			return nil
		})
		if err != nil {
			alertMutationError(w, err)
			return
		}
		json.NewEncoder(w).Encode(map[string]interface{}{"success": true})
		return
	}

	http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
}

func handleTestTelegram(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}

	username := r.Header.Get("X-Auth-User")
	cfg, ok := loadRequestAlerts(w, r)
	if !ok {
		return
	}

	if cfg.Telegram.BotToken == "" || cfg.Telegram.ChatID == "" {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusBadRequest)
		json.NewEncoder(w).Encode(map[string]string{"error": "Bot token and Chat ID are required"})
		return
	}

	testMsg := "🧪 *SalarySleuth Test*\n\nTelegram integration is working\\! You will receive job alerts here\\."
	sendErr := sendCurrentAlert(username, cfg, testMsg, true)

	w.Header().Set("Content-Type", "application/json")
	// Verifying keeps the destination, so it cancels nothing.
	_, err := mutateUserAlerts(username, cfg, alertEdit{}, func(current *UserAlertConfig) error {
		if current.Revision != cfg.Revision {
			return errAlertSettingsChanged
		}
		if sendErr != nil {
			return &alertHTTPError{http.StatusBadRequest, "Test failed; check Telegram settings and try again"}
		}
		current.Telegram.Verified = true
		current.Telegram.Enabled = true
		return nil
	})
	if err != nil {
		alertMutationError(w, err)
		return
	}

	json.NewEncoder(w).Encode(map[string]interface{}{"success": true, "message": "Test message sent! Check your Telegram."})
}

func handleSchedules(w http.ResponseWriter, r *http.Request) {
	username := r.Header.Get("X-Auth-User")
	w.Header().Set("Content-Type", "application/json")

	if r.Method == http.MethodGet {
		cfg, ok := loadRequestAlerts(w, r)
		if !ok {
			return
		}
		json.NewEncoder(w).Encode(cfg.Schedules)
		return
	}

	if r.Method == http.MethodPost {
		var sched ScheduledScan
		if err := json.NewDecoder(r.Body).Decode(&sched); err != nil {
			http.Error(w, "Invalid request", http.StatusBadRequest)
			return
		}

		if sched.Name == "" {
			w.WriteHeader(http.StatusBadRequest)
			json.NewEncoder(w).Encode(map[string]string{"error": "Schedule name is required"})
			return
		}
		if sched.Type == "custom" && sched.Query == "" {
			w.WriteHeader(http.StatusBadRequest)
			json.NewEncoder(w).Encode(map[string]string{"error": "Search query is required for custom scans"})
			return
		}
		if sched.Hour < 0 || sched.Hour > 23 || sched.Minute < 0 || sched.Minute > 59 {
			w.WriteHeader(http.StatusBadRequest)
			json.NewEncoder(w).Encode(map[string]string{"error": "Invalid time"})
			return
		}

		cfg, ok := loadRequestAlerts(w, r)
		if !ok {
			return
		}

		cfg, err := mutateUserAlerts(username, cfg, alertEdit{scheduleID: sched.ID}, func(current *UserAlertConfig) error {
			if !current.Telegram.Verified {
				return &alertHTTPError{http.StatusBadRequest, "Configure and verify Telegram first"}
			}
			if sched.ID == "" && len(current.Schedules) >= 10 {
				return &alertHTTPError{http.StatusBadRequest, "Maximum 10 schedules allowed"}
			}
			sched.Revision = generateEntryID()
			if sched.ID == "" {
				sched.ID = generateEntryID()
				sched.CreatedAt = time.Now().Format(time.RFC3339)
				sched.Enabled = true
				current.Schedules = append(current.Schedules, sched)
			} else {
				found := false
				for i, s := range current.Schedules {
					if s.ID == sched.ID {
						sched.CreatedAt = s.CreatedAt
						sched.LastRun = s.LastRun
						sched.LastResult = s.LastResult
						current.Schedules[i] = sched
						found = true
						break
					}
				}
				if !found {
					return &alertHTTPError{http.StatusNotFound, "Schedule not found"}
				}
			}

			return nil
		})
		if err != nil {
			alertMutationError(w, err)
			return
		}

		json.NewEncoder(w).Encode(map[string]interface{}{"success": true, "schedules": cfg.Schedules})
		return
	}

	http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
}

func handleDeleteSchedule(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}

	username := r.Header.Get("X-Auth-User")
	var req struct {
		ID string `json:"id"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil || req.ID == "" {
		http.Error(w, "Invalid request", http.StatusBadRequest)
		return
	}

	cfg, ok := loadRequestAlerts(w, r)
	if !ok {
		return
	}
	cfg, err := mutateUserAlerts(username, cfg, alertEdit{scheduleID: req.ID}, func(current *UserAlertConfig) error {
		newSchedules := make([]ScheduledScan, 0)
		for _, s := range current.Schedules {
			if s.ID != req.ID {
				newSchedules = append(newSchedules, s)
			}
		}
		current.Schedules = newSchedules
		return nil
	})

	w.Header().Set("Content-Type", "application/json")
	if err != nil {
		alertMutationError(w, err)
		return
	}
	json.NewEncoder(w).Encode(map[string]interface{}{"success": true, "schedules": cfg.Schedules})
}

type alertHTTPError struct {
	status  int
	message string
}

func (e *alertHTTPError) Error() string { return e.message }
func alertMutationError(w http.ResponseWriter, err error) {
	var client *alertHTTPError
	switch {
	case errors.Is(err, errAlertSettingsChanged):
		jsonError(w, errAlertSettingsChanged.Error(), http.StatusConflict)
	case errors.As(err, &client):
		jsonError(w, client.message, client.status)
	default:
		jsonError(w, "Cannot save alert settings; check file access and try again", http.StatusInternalServerError)
	}
}

func handleIndex(w http.ResponseWriter, r *http.Request) {
	stored := storageSpan(r.Context(), "read saved jobs list")
	store := loadJobStore()
	stored()
	cfg, _ := LoadConfig()

	// Sort jobs by FirstSeen (newest first)
	sort.Slice(store.Jobs, func(i, j int) bool {
		return store.Jobs[i].FirstSeen.After(store.Jobs[j].FirstSeen)
	})

	// Tag all jobs
	taggedJobs := dropRepeats(TagJobs(store.Jobs, cfg))

	w.Header().Set("Content-Type", "text/html; charset=utf-8")

	html := generateInteractiveHTML(taggedJobs, store.LastUpdated, cfg)
	w.Write([]byte(html))
}

func generateInteractiveHTML(jobs []TaggedJob, lastUpdated time.Time, cfg *AppConfig) string {
	if jobs == nil {
		jobs = []TaggedJob{}
	}
	// Convert jobs to JSON for JavaScript
	jobsJSON, _ := json.Marshal(jobs)
	configJSON, _ := json.Marshal(sanitizeConfigForPublic(cfg))
	statesJSON, _ := json.Marshal(stateCodes)

	lastUpdatedStr := "Never"
	if !lastUpdated.IsZero() {
		lastUpdatedStr = lastUpdated.Format("January 2, 2006 at 3:04 PM")
	}

	jobsStr := string(jobsJSON)
	configStr := string(configJSON)

	// Build HTML using string replacement instead of fmt.Sprintf
	html := `<!DOCTYPE html>
<html lang="en">
<head>
	<meta charset="UTF-8">
	<meta name="viewport" content="width=device-width, initial-scale=1.0">
	<title>SalarySleuth | Job Search</title>
	<link rel="icon" type="image/svg+xml" href="data:image/svg+xml,%3Csvg xmlns='http://www.w3.org/2000/svg' viewBox='0 0 100 100'%3E%3Cdefs%3E%3ClinearGradient id='g' x1='0%25' y1='0%25' x2='100%25' y2='100%25'%3E%3Cstop offset='0%25' style='stop-color:%2383a598'/%3E%3Cstop offset='100%25' style='stop-color:%235b8587'/%3E%3C/linearGradient%3E%3C/defs%3E%3Crect width='100' height='100' rx='20' fill='%231d2021'/%3E%3Cpath d='M50 15 L80 30 L80 55 C80 70 65 82 50 88 C35 82 20 70 20 55 L20 30 Z' fill='none' stroke='url(%23g)' stroke-width='4'/%3E%3Ctext x='50' y='62' text-anchor='middle' font-family='monospace' font-size='28' font-weight='bold' fill='%2383a598'%3E$%3C/text%3E%3C/svg%3E">
	<link rel="preconnect" href="https://fonts.googleapis.com">
	<link rel="preconnect" href="https://fonts.gstatic.com" crossorigin>
	<link href="https://fonts.googleapis.com/css2?family=JetBrains+Mono:wght@400;500;600;700&family=Inter:wght@400;500;600;700&display=swap" rel="stylesheet">
	<style>
		/* Gruvbox dark (https://github.com/morhetz/gruvbox), with less yellow: muted blue accents and more neutral text. */
		:root {
			color-scheme: dark;
			--bg-primary: #1d2021;
			--bg-secondary: #282828;
			--bg-card: #32302f;
			--bg-card-hover: #3c3836;
			--accent-primary: #83a598;
			--accent-secondary: #5b8587;
			--accent-glow: rgba(131, 165, 152, 0.15);
			--text-primary: #e6dfd0;
			--text-secondary: #b9b0a2;
			--text-muted: #a69c8f;
			--border-color: #504945;
			--border-soft: #3c3836;
			--salary: #d8a657;
			--danger: #fb4934;
			--warning: #fe8019;
		}

		* { margin: 0; padding: 0; box-sizing: border-box; }
		hr { border: 0; border-top: 1px solid var(--border-color); }
		::placeholder { color: var(--text-muted); opacity: 1; }

		body {
			font-family: 'Inter', -apple-system, BlinkMacSystemFont, sans-serif;
			background: var(--bg-primary);
			color: var(--text-primary);
			min-height: 100vh;
			line-height: 1.6;
		}

		a { color: var(--accent-primary); }
		button, input, select { font-family: inherit; }
		:focus-visible { outline: 2px solid var(--accent-primary); outline-offset: 2px; }

		.container { max-width: 1240px; margin: 0 auto; padding: 0 1.5rem 1.5rem; }

		.topbar { position: sticky; top: 0; z-index: 100; background: var(--bg-primary); border-bottom: 1px solid var(--border-soft); }
		.topbar-inner { max-width: 1240px; margin: 0 auto; padding: 0.75rem 1.5rem; display: flex; align-items: center; justify-content: space-between; gap: 0.5rem 1.5rem; flex-wrap: wrap; }
		.logo { font-size: 1.15rem; font-weight: 700; letter-spacing: -0.02em; color: var(--accent-primary); text-decoration: none; }
		.logo span { color: var(--text-primary); }
		.topnav { display: flex; align-items: center; gap: 0.25rem; flex-wrap: wrap; }
		.nav-btn { background: transparent; border: 0; border-radius: 8px; color: var(--text-secondary); padding: 0 0.7rem; height: 36px; font-size: 0.85rem; font-weight: 500; cursor: pointer; white-space: nowrap; transition: background 0.15s, color 0.15s; }
		.nav-btn:hover { background: var(--bg-card); color: var(--text-primary); }
		#user-info { display: flex; align-items: center; gap: 0.25rem; margin-left: 0.5rem; padding-left: 0.75rem; border-left: 1px solid var(--border-color); }
		#user-info .auth-hint { font-size: 0.8rem; }

		.hero { padding: 2.75rem 0 1.75rem; }
		.hero h1 { font-size: 2rem; font-weight: 700; letter-spacing: -0.03em; line-height: 1.2; }
		.tagline { color: var(--text-secondary); font-size: 1rem; margin-top: 0.4rem; }
		.hero-search { margin-top: 1.5rem; }
		.hero-search-row { display: flex; gap: 0.6rem; flex-wrap: wrap; }
		.hero-search-row input { flex: 1; min-width: 200px; height: 48px; padding: 0 1rem; background: var(--bg-secondary); border: 1px solid var(--border-color); border-radius: 10px; color: var(--text-primary); font-size: 1rem; }
		.hero-search-row input:focus { outline: none; border-color: var(--accent-primary); box-shadow: 0 0 0 3px var(--accent-glow); }
		.hero-search-row button { height: 48px; padding: 0 1.4rem; font-size: 0.95rem; border-radius: 10px; }
		.international { margin-top: 0.75rem; }
		.presets { display: flex; flex-wrap: wrap; gap: 0.5rem; margin-top: 0.85rem; }
		.preset { height: 34px; padding: 0 0.9rem; border-radius: 17px; border: 1px solid var(--border-color); background: transparent; color: var(--text-secondary); font-size: 0.82rem; font-weight: 500; cursor: pointer; transition: all 0.15s; }
		.preset:hover:not(:disabled) { border-color: var(--accent-primary); color: var(--text-primary); }
		.preset:disabled { opacity: 0.5; cursor: not-allowed; }
		.preset.active { background: rgba(131, 165, 152, 0.15); border-color: var(--accent-primary); color: var(--accent-primary); opacity: 1; }
		#search-status-msg { margin-top: 0.85rem; font-size: 0.85rem; color: var(--text-secondary); }

		.source-row { padding: 0.5rem 0; font-size: 0.85rem; overflow-wrap: anywhere; }
		.source-row strong { text-transform: capitalize; }
		.source-row .source-ok { color: var(--accent-primary); }
		.source-row .source-problem { color: var(--warning); }
		.source-row details { margin-top: 0.25rem; color: var(--text-secondary); }
		.source-row summary { cursor: pointer; }

		.filters-panel { background: var(--bg-secondary); border: 1px solid var(--border-soft); border-radius: 12px; padding: 1rem; }
		.filters-toggle { display: none; }
		.filters-top { display: flex; gap: 0.6rem; }
		.filters-top input { flex: 1; min-width: 0; }
		.filters-body { margin-top: 0.75rem; }
		.filters-grid { display: grid; grid-template-columns: repeat(auto-fit, minmax(150px, 1fr)); gap: 0.6rem; }
		.filters-row { display: flex; flex-wrap: wrap; align-items: center; gap: 0.5rem; margin-top: 0.75rem; }
		.filters-row .field { flex: 1; min-width: 200px; }
		.field { width: 100%; height: 40px; padding: 0 0.8rem; background: var(--bg-card); border: 1px solid transparent; border-radius: 8px; color: var(--text-primary); font-size: 0.875rem; transition: border-color 0.15s; }
		.field:hover { border-color: var(--border-color); }
		.field:focus { outline: none; border-color: var(--accent-primary); }
		select.field { cursor: pointer; appearance: none; padding-right: 2rem; text-overflow: ellipsis; background-image: url("data:image/svg+xml,%3Csvg xmlns='http://www.w3.org/2000/svg' width='12' height='12' viewBox='0 0 12 12' fill='none' stroke='%23b9b0a2' stroke-width='1.5'%3E%3Cpath d='M2.5 4.5L6 8l3.5-3.5'/%3E%3C/svg%3E"); background-repeat: no-repeat; background-position: right 0.75rem center; }

		.chip { position: relative; display: inline-flex; align-items: center; height: 34px; padding: 0 0.9rem; border-radius: 17px; border: 1px solid var(--border-color); color: var(--text-secondary); font-size: 0.82rem; font-weight: 500; white-space: nowrap; transition: all 0.15s; }
		.chip:hover { color: var(--text-primary); border-color: var(--text-muted); }
		.chip input { position: absolute; inset: 0; width: 100%; height: 100%; opacity: 0; cursor: pointer; }
		.chip:has(input:checked) { background: rgba(131, 165, 152, 0.15); border-color: var(--accent-primary); color: var(--accent-primary); }
		.chip:has(input:focus-visible) { outline: 2px solid var(--accent-primary); outline-offset: 2px; }

		.btn-reset { background: transparent; border: 0; color: var(--text-secondary); height: 34px; padding: 0 0.7rem; border-radius: 8px; font-size: 0.82rem; font-weight: 500; cursor: pointer; white-space: nowrap; transition: all 0.15s; }
		.btn-reset:hover { background: var(--bg-card); color: var(--text-primary); }

		.results-bar { display: flex; align-items: center; justify-content: space-between; gap: 0.5rem 1rem; flex-wrap: wrap; margin: 1.75rem 0 1rem; }
		.results-bar h2 { font-size: 1.15rem; font-weight: 600; letter-spacing: -0.01em; overflow-wrap: anywhere; }
		.results-meta { color: var(--text-muted); font-size: 0.82rem; }
		.results-meta strong { color: var(--text-primary); font-weight: 600; }
		.results-actions { display: flex; gap: 0.25rem; flex-wrap: wrap; }

		.jobs-grid { display: grid; grid-template-columns: repeat(auto-fill, minmax(min(340px, 100%), 1fr)); gap: 1rem; }

		.job-card { display: flex; flex-direction: column; background: var(--bg-secondary); border: 1px solid var(--border-soft); border-radius: 12px; padding: 1.25rem; min-width: 0; transition: border-color 0.15s, background 0.15s; }
		.job-card:hover { border-color: var(--border-color); background: #2c2b2a; }
		.job-card.excluded { opacity: 0.6; }

		.job-header { display: flex; justify-content: space-between; align-items: center; gap: 0.5rem; margin-bottom: 0.35rem; }
		.company-name { font-size: 0.82rem; font-weight: 500; color: var(--text-secondary); overflow-wrap: anywhere; }
		.link-btn { background: none; border: 0; padding: 0; font: inherit; color: var(--accent-primary); cursor: pointer; text-decoration: underline; }
		.job-age { font-size: 0.75rem; color: var(--text-muted); white-space: nowrap; }
		.job-age.new { color: var(--accent-primary); font-weight: 600; }
		.job-title { font-size: 1.05rem; font-weight: 600; letter-spacing: -0.01em; color: var(--text-primary); line-height: 1.35; overflow-wrap: anywhere; }

		.job-meta { display: flex; flex-wrap: wrap; gap: 0.2rem 0.9rem; margin-top: 0.4rem; }
		.job-meta span { display: flex; align-items: center; gap: 0.3rem; font-size: 0.8rem; color: var(--text-muted); }
		.job-meta svg { flex-shrink: 0; }
		.email-alert { display: flex; justify-content: space-between; align-items: center; gap: 0.75rem; padding: 0.4rem 0; }
		.email-row { display: flex; flex-wrap: wrap; gap: 0.5rem; margin-bottom: 0.6rem; }
		.email-row.hidden { display: none; }
		.email-row .field { flex: 1; min-width: 180px; max-width: 360px; }
		.saved-stages { display: flex; flex-wrap: wrap; gap: 0.4rem; margin-bottom: 0.75rem; }
		.saved-stages:empty { display: none; }
		.saved-job-actions .field { width: auto; }
		.saved-job-note { width: 100%; min-height: 2.6rem; margin-bottom: 0.5rem; padding: 0.5rem 0.75rem; resize: vertical; font: inherit; font-size: 0.85rem; }
		.job-places { font-size: 0.8rem; color: var(--text-secondary); margin-top: 0.4rem; }
		.job-places summary { cursor: pointer; }
		.job-places ul { list-style: none; max-height: 14rem; overflow-y: auto; margin-top: 0.3rem; }
		.job-places li { padding: 0.2rem 0; }
		.job-places a { color: var(--accent-primary); }
		.job-source { text-transform: capitalize; }

		.salary-info { display: flex; flex-direction: column; gap: 0.15rem; margin-top: 0.9rem; }
		.salary-badge { font-size: 1.05rem; font-weight: 600; font-variant-numeric: tabular-nums; }
		.salary-badge small { font-size: 0.75rem; font-weight: 400; color: var(--text-muted); margin-left: 0.25rem; }
		.salary-badge.posting { color: var(--salary); }
		.levels-link { color: var(--text-secondary); text-underline-offset: 2px; }
		.levels-link:hover { color: var(--text-primary); }

		.job-tags { display: flex; flex-wrap: wrap; gap: 0.35rem; margin-top: 0.9rem; }
		.job-tags:empty { display: none; }
		.badge { font-size: 0.72rem; font-weight: 500; padding: 0.15rem 0.55rem; border-radius: 6px; background: var(--bg-card-hover); color: var(--text-secondary); }
		.badge-category { background: rgba(131, 165, 152, 0.15); color: var(--accent-primary); }
		.badge-cert { background: rgba(211, 134, 155, 0.15); color: #d3869b; }
		.badge-excluded { background: rgba(251, 73, 52, 0.15); color: var(--danger); }

		.job-actions { display: flex; gap: 0.5rem; align-items: center; margin-top: auto; padding-top: 1.1rem; }
		.apply-btn { display: inline-flex; align-items: center; gap: 0.35rem; height: 36px; padding: 0 1rem; border-radius: 8px; background: rgba(131, 165, 152, 0.15); color: var(--accent-primary); font-size: 0.85rem; font-weight: 600; text-decoration: none; transition: all 0.15s; }
		.apply-btn:hover { background: var(--accent-primary); color: var(--bg-primary); }
		.apply-btn[aria-disabled] { opacity: 0.5; }

		@keyframes pulse { 0%, 100% { opacity: 1; } 50% { opacity: 0.7; } }

		footer { text-align: center; padding: 1.5rem 0; margin-top: 2.5rem; border-top: 1px solid var(--border-soft); color: var(--text-muted); font-size: 0.8rem; }
		footer a { text-decoration: none; }

		.empty-state {
			text-align: center;
			padding: 3rem 2rem;
			color: var(--text-secondary);
			grid-column: 1 / -1;
		}
		.empty-state svg { width: 60px; height: 60px; color: var(--text-muted); margin-bottom: 1rem; }
		.empty-state h2 { font-size: 1.25rem; margin-bottom: 0.5rem; }

		.modal {
			position: fixed;
			inset: 0;
			background: rgba(0, 0, 0, 0.8);
			display: flex;
			align-items: center;
			justify-content: center;
			z-index: 1001;
		}
		.modal-content {
			background: var(--bg-secondary);
			border: 1px solid var(--border-color);
			border-radius: 14px;
			padding: 2rem;
			width: 90%;
			max-width: 420px;
		}
		.modal-content h2 {
			color: var(--accent-primary);
			margin-bottom: 1.5rem;
			font-size: 1.3rem;
		}
		.form-group {
			margin-bottom: 1rem;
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
			padding: 0.6rem 0.8rem;
			background: var(--bg-card);
			border: 1px solid var(--border-color);
			border-radius: 8px;
			color: var(--text-primary);
			font-size: 0.9rem;
			font-family: 'Inter', sans-serif;
		}
		.form-group input:focus { outline: none; border-color: var(--accent-primary); }
		.form-group input::placeholder { color: var(--text-muted); }
		.form-error {
			color: var(--danger);
			font-size: 0.85rem;
			margin-bottom: 1rem;
			padding: 0.5rem;
			background: rgba(251, 73, 52, 0.1);
			border-radius: 6px;
		}
		.form-success {
			color: var(--accent-primary);
			font-size: 0.85rem;
			margin-bottom: 1rem;
			padding: 0.5rem;
			background: rgba(131, 165, 152, 0.1);
			border-radius: 6px;
		}
		.form-actions {
			display: flex;
			gap: 0.75rem;
			margin-top: 1.5rem;
		}
		.btn-primary {
			flex: 1;
			padding: 0.65rem 1rem;
			background: var(--accent-primary);
			color: var(--bg-primary);
			border: none;
			border-radius: 8px;
			font-size: 0.9rem;
			font-weight: 600;
			cursor: pointer;
			font-family: 'Inter', sans-serif;
			transition: all 0.2s;
		}
		.btn-primary:hover { background: #96b5aa; }
		.btn-secondary {
			flex: 1;
			padding: 0.65rem 1rem;
			background: transparent;
			color: var(--text-secondary);
			border: 1px solid var(--border-color);
			border-radius: 8px;
			font-size: 0.9rem;
			cursor: pointer;
			font-family: 'Inter', sans-serif;
		}
		.btn-secondary:hover { border-color: var(--text-secondary); }

		.admin-panel {
			background: var(--bg-secondary);
			border: 1px solid var(--border-soft);
			scroll-margin-top: 5rem;
			border-radius: 12px;
			padding: 1.5rem;
			margin-bottom: 1.5rem;
		}
		.admin-panel > h2 {
			color: var(--text-primary);
			font-size: 1.1rem;
			margin-bottom: 1.25rem;
			cursor: pointer;
		}
		.admin-section {
			margin-bottom: 1.5rem;
			padding-bottom: 1.5rem;
			border-bottom: 1px solid var(--border-color);
		}
		.admin-section:last-child { margin-bottom: 0; padding-bottom: 0; border-bottom: none; }
		.admin-section h3 { font-size: 0.9rem; color: var(--text-secondary); margin-bottom: 0.75rem; }
		.token-form {
			display: flex;
			gap: 0.75rem;
			align-items: center;
			flex-wrap: wrap;
		}
		.admin-select {
			padding: 0.5rem 0.8rem;
			background: var(--bg-card);
			border: 1px solid var(--border-color);
			border-radius: 6px;
			color: var(--text-primary);
			font-size: 0.85rem;
			font-family: 'Inter', sans-serif;
			cursor: pointer;
		}
		.admin-select:focus { outline: none; border-color: var(--accent-primary); }
		.generated-token {
			margin-top: 1rem;
			padding: 1rem;
			background: var(--bg-card);
			border: 1px solid var(--accent-primary);
			border-radius: 8px;
		}
		.generated-token label { display: block; font-size: 0.75rem; color: var(--text-muted); margin-bottom: 0.5rem; }
		.token-display { display: flex; align-items: center; gap: 0.75rem; }
		.token-display code {
			flex: 1;
			font-family: 'JetBrains Mono', monospace;
			font-size: 0.8rem;
			color: var(--accent-primary);
			word-break: break-all;
			padding: 0.5rem;
			background: var(--bg-primary);
			border-radius: 4px;
		}
		.btn-sm {
			padding: 0.35rem 0.7rem;
			background: transparent;
			color: var(--accent-primary);
			border: 1px solid var(--accent-primary);
			border-radius: 6px;
			font-size: 0.75rem;
			cursor: pointer;
			font-family: 'Inter', sans-serif;
			white-space: nowrap;
			transition: all 0.2s;
		}
		.btn-sm:hover { background: var(--accent-primary); color: var(--bg-primary); }
		.btn-danger { color: var(--danger); border-color: var(--danger); }
		.btn-danger:hover { background: var(--danger); color: white; }
		.admin-table {
			width: 100%;
			border-collapse: collapse;
			font-size: 0.85rem;
			overflow-x: auto;
			display: block;
		}
		.admin-table th {
			text-align: left;
			padding: 0.5rem;
			color: var(--text-muted);
			font-size: 0.7rem;
			text-transform: uppercase;
			letter-spacing: 0.5px;
			border-bottom: 1px solid var(--border-color);
		}
		.admin-table td {
			padding: 0.5rem;
			color: var(--text-primary);
			border-bottom: 1px solid rgba(80, 73, 69, 0.5);
		}
		.admin-table code { font-family: 'JetBrains Mono', monospace; font-size: 0.75rem; color: var(--text-secondary); }
		.badge-role-admin { background: rgba(254, 128, 25, 0.15); color: var(--warning); padding: 0.15rem 0.4rem; border-radius: 4px; font-size: 0.7rem; font-weight: 600; }
		.badge-role-user { background: rgba(131, 165, 152, 0.15); color: #83a598; padding: 0.15rem 0.4rem; border-radius: 4px; font-size: 0.7rem; font-weight: 600; }
		.badge-status-used { background: rgba(168, 153, 132, 0.15); color: var(--text-muted); padding: 0.15rem 0.4rem; border-radius: 4px; font-size: 0.7rem; }
		.badge-status-expired { background: rgba(251, 73, 52, 0.15); color: var(--danger); padding: 0.15rem 0.4rem; border-radius: 4px; font-size: 0.7rem; }
		.badge-status-active { background: rgba(131, 165, 152, 0.15); color: var(--accent-primary); padding: 0.15rem 0.4rem; border-radius: 4px; font-size: 0.7rem; }

		.btn-login {
			display: inline-flex;
			align-items: center;
			justify-content: center;
			gap: 0.4rem;
			background: transparent;
			border: 1px solid var(--accent-primary);
			color: var(--accent-primary);
			padding: 0 1rem;
			height: 36px;
			border-radius: 8px;
			font-size: 0.8rem;
			font-weight: 600;
			cursor: pointer;
			transition: all 0.2s;
			font-family: 'Inter', sans-serif;
			white-space: nowrap;
		}
		.btn-login:hover {
			background: var(--accent-primary);
			color: var(--bg-primary);
		}
		.auth-hint {
			font-size: 0.7rem;
			color: var(--text-muted);
			text-align: center;
		}

		.hidden { display: none !important; }

		.refresh-btn {
			display: inline-flex;
			align-items: center;
			justify-content: center;
			gap: 0.4rem;
			background: var(--accent-primary);
			color: var(--bg-primary);
			border: none;
			padding: 0 1rem;
			height: 36px;
			border-radius: 8px;
			font-size: 0.8rem;
			font-weight: 600;
			cursor: pointer;
			transition: all 0.3s;
			font-family: 'Inter', sans-serif;
			white-space: nowrap;
		}
		.refresh-btn:hover:not(:disabled) {
			background: #96b5aa;
		}
		.refresh-btn:disabled {
			opacity: 0.5;
			cursor: not-allowed;
			background: var(--bg-card);
			color: var(--text-muted);
		}
		.refresh-btn.quiet { background: transparent; border: 1px solid var(--border-color); color: var(--text-secondary); }
		.refresh-btn.quiet:hover:not(:disabled) { background: var(--bg-card); color: var(--text-primary); }
		.refresh-btn.refreshing {
			animation: pulse 1.5s infinite;
		}
		.refresh-btn svg {
			width: 16px;
			height: 16px;
		}
		.refresh-btn.refreshing svg {
			animation: spin 1s linear infinite;
		}
		@keyframes spin {
			from { transform: rotate(0deg); }
			to { transform: rotate(360deg); }
		}
		.searching-spinner {
			width: 48px;
			height: 48px;
			border: 4px solid var(--border-color);
			border-top-color: var(--accent-primary);
			border-radius: 50%;
			animation: spin 1s linear infinite;
			margin: 0 auto 1rem;
		}

		.toast-container {
			position: fixed;
			bottom: 1.5rem;
			right: 1.5rem;
			z-index: 1000;
			display: flex;
			flex-direction: column;
			gap: 0.75rem;
		}
		.toast {
			background: var(--bg-card);
			border: 1px solid var(--border-color);
			border-radius: 10px;
			padding: 1rem 1.25rem;
			min-width: 300px;
			max-width: 400px;
			box-shadow: 0 10px 30px rgba(0, 0, 0, 0.4);
			animation: slideIn 0.3s ease-out;
			display: flex;
			align-items: flex-start;
			gap: 0.75rem;
		}
		.toast.success { border-color: var(--accent-primary); }
		.toast.error { border-color: var(--danger); }
		.toast.warning { border-color: var(--warning); }
		.toast.info { border-color: #83a598; }
		.toast-icon {
			font-size: 1.25rem;
			flex-shrink: 0;
		}
		.toast-content { flex: 1; }
		.toast-title {
			font-weight: 600;
			font-size: 0.9rem;
			margin-bottom: 0.25rem;
		}
		.toast-message {
			font-size: 0.8rem;
			color: var(--text-secondary);
			line-height: 1.4;
		}
		.toast-close {
			background: none;
			border: none;
			color: var(--text-muted);
			cursor: pointer;
			padding: 0;
			font-size: 1.25rem;
			line-height: 1;
		}
		.toast-close:hover { color: var(--text-primary); }
		@keyframes slideIn {
			from { transform: translateX(100%); opacity: 0; }
			to { transform: translateX(0); opacity: 1; }
		}
		@keyframes slideOut {
			from { transform: translateX(0); opacity: 1; }
			to { transform: translateX(100%); opacity: 0; }
		}
		.toast.hiding { animation: slideOut 0.3s ease-in forwards; }

		.history-panel {
			background: var(--bg-secondary);
			border: 1px solid var(--border-soft);
			scroll-margin-top: 5rem;
			border-radius: 12px;
			padding: 1.5rem;
			margin-bottom: 1.5rem;
		}
		.history-panel > .history-header {
			display: flex;
			justify-content: space-between;
			align-items: center;
			margin-bottom: 1rem;
		}
		.history-panel > .history-header h2 {
			color: var(--text-primary);
			font-size: 1.1rem;
			cursor: pointer;
		}
		.history-header-actions {
			display: flex;
			gap: 0.5rem;
			align-items: center;
		}
		.history-list {
			max-height: 400px;
			overflow-y: auto;
		}
		.history-entry {
			display: flex;
			align-items: flex-start;
			gap: 0.75rem;
			padding: 0.75rem;
			border-bottom: 1px solid rgba(80, 73, 69, 0.5);
			transition: background 0.2s;
		}
		.history-entry:hover { background: var(--bg-card); border-radius: 8px; }
		.history-entry:last-child { border-bottom: none; }
		.history-clickable { cursor: pointer; }
		.history-clickable:hover { background: rgba(131, 165, 152, 0.08); border-radius: 8px; }
		.history-view-hint { color: var(--accent-primary); font-size: 0.7rem; margin-left: 0.5rem; }
		.history-icon {
			flex-shrink: 0;
			width: 32px;
			height: 32px;
			border-radius: 8px;
			display: flex;
			align-items: center;
			justify-content: center;
			font-size: 0.85rem;
		}
		.history-icon.filter-type {
			background: rgba(131, 165, 152, 0.1);
			color: var(--accent-primary);
		}
		.history-icon.search-type {
			background: rgba(131, 165, 152, 0.1);
			color: #83a598;
		}
		.history-details { flex: 1; min-width: 0; }
		.history-summary {
			font-size: 0.85rem;
			color: var(--text-primary);
			margin-bottom: 0.25rem;
		}
		.history-meta {
			font-size: 0.7rem;
			color: var(--text-muted);
			display: flex;
			gap: 0.75rem;
			flex-wrap: wrap;
		}
		.history-tags {
			display: flex;
			flex-wrap: wrap;
			gap: 0.3rem;
			margin-top: 0.3rem;
		}
		.history-tag {
			font-size: 0.6rem;
			padding: 0.1rem 0.35rem;
			border-radius: 3px;
			background: rgba(131, 165, 152, 0.1);
			color: var(--accent-primary);
			border: 1px solid rgba(131, 165, 152, 0.2);
		}
		.history-result-count {
			font-family: 'JetBrains Mono', monospace;
			font-size: 0.75rem;
			color: var(--accent-primary);
			flex-shrink: 0;
		}
		.history-replay {
			flex-shrink: 0;
			background: none;
			border: 1px solid var(--border-color);
			color: var(--text-muted);
			padding: 0.3rem 0.5rem;
			border-radius: 5px;
			font-size: 0.65rem;
			cursor: pointer;
			transition: all 0.2s;
		}
		.history-replay:hover {
			border-color: var(--accent-primary);
			color: var(--accent-primary);
		}
		.history-empty {
			text-align: center;
			padding: 2rem;
			color: var(--text-muted);
			font-size: 0.85rem;
		}
		.admin-history-user {
			font-size: 0.9rem;
			font-weight: 600;
			color: var(--accent-primary);
			padding: 0.5rem 0;
			margin-top: 0.75rem;
			border-top: 1px solid var(--border-color);
		}
		.admin-history-user:first-child {
			margin-top: 0;
			border-top: none;
		}

		.save-btn {
			background: none;
			border: 1px solid var(--border-color);
			color: var(--text-muted);
			padding: 0.4rem 0.8rem;
			border-radius: 8px;
			font-size: 0.8rem;
			cursor: pointer;
			transition: all 0.2s;
			display: inline-flex;
			align-items: center;
			gap: 0.3rem;
			font-family: 'Inter', sans-serif;
		}
		.save-btn:hover {
			border-color: var(--warning);
			color: var(--warning);
		}
		.save-btn.saved {
			border-color: var(--warning);
			color: var(--warning);
			background: rgba(254, 128, 25, 0.1);
		}
		.saved-job-card {
			background: var(--bg-card);
			border: 1px solid var(--border-color);
			border-radius: 10px;
			padding: 1rem;
			margin-bottom: 0.75rem;
			transition: all 0.2s;
		}
		.saved-job-card:hover {
			border-color: var(--accent-primary);
			background: var(--bg-card-hover);
		}
		.saved-job-header {
			display: flex;
			justify-content: space-between;
			align-items: flex-start;
			gap: 0.5rem;
		}
		.saved-job-company {
			font-size: 0.75rem;
			color: var(--text-muted);
			text-transform: uppercase;
			letter-spacing: 0.3px;
			margin-bottom: 0.25rem;
		}
		.saved-job-title {
			font-size: 0.95rem;
			font-weight: 600;
			color: var(--text-primary);
			margin-bottom: 0.35rem;
		}
		.saved-job-meta {
			font-size: 0.75rem;
			color: var(--text-muted);
			display: flex;
			gap: 0.75rem;
			flex-wrap: wrap;
			margin-bottom: 0.5rem;
		}
		.saved-job-actions {
			display: flex;
			gap: 0.5rem;
			align-items: center;
		}

		.cancel-search-btn {
			background: transparent;
			border: 1px solid var(--danger);
			color: var(--danger);
			padding: 0.5rem 1rem;
			border-radius: 8px;
			font-size: 0.8rem;
			font-weight: 600;
			cursor: pointer;
			transition: all 0.2s;
			font-family: 'Inter', sans-serif;
		}
		.cancel-search-btn:hover {
			background: var(--danger);
			color: white;
		}

		@media (max-width: 768px) {
			.container { padding: 0 1rem 1rem; }
			.topbar { position: static; }
			.topbar-inner { padding: 0.6rem 1rem; }
			.topnav { margin: 0 -0.5rem; }
			.nav-btn { padding: 0 0.5rem; }
			#user-info { margin-left: 0; padding-left: 0.5rem; border-left: 0; }
			.presets { flex-wrap: nowrap; overflow-x: auto; margin-right: -1rem; padding-right: 1rem; scrollbar-width: none; }
			.preset { flex-shrink: 0; }
			.results-actions { margin-left: -0.7rem; }
			.hero { padding: 1.5rem 0 1.25rem; }
			.hero h1 { font-size: 1.5rem; }
			.filters-toggle { display: inline-flex; align-items: center; height: 40px; background: var(--bg-card); }
			.filters-body:not(.open) { display: none; }
			.filters-grid { grid-template-columns: 1fr 1fr; }
			.toast-container { left: 1rem; right: 1rem; }
			.toast { min-width: auto; }
		}
		@media (prefers-reduced-motion: reduce) {
			*, *::before, *::after { animation-duration: 0.01ms !important; transition-duration: 0.01ms !important; }
		}
	</style>
</head>
<body>
	<div id="toast-container" class="toast-container"></div>
	
	<header class="topbar">
		<div class="topbar-inner">
			<a href="/" class="logo">Salary<span>Sleuth</span></a>
			<nav class="topnav" id="auth-actions" aria-label="Account">
				<button id="saved-jobs-btn" class="nav-btn hidden" onclick="toggleSavedJobsPanel()">Saved</button>
				<button id="history-btn" class="nav-btn hidden" onclick="toggleHistoryPanel()">History</button>
				<button id="alerts-btn" class="nav-btn hidden" onclick="toggleAlertsPanel()">Alerts</button>
				<button id="admin-history-btn" class="nav-btn hidden" onclick="toggleAdminHistoryPanel()">All History</button>
				<button id="admin-panel-btn" class="nav-btn hidden" onclick="toggleAdminPanel()">Admin</button>
				<div id="user-info" style="display:none">
					<span id="user-display" class="auth-hint"></span>
					<button class="nav-btn" onclick="logout()">Logout</button>
				</div>
				<div id="anon-actions" style="display:none">
					<button class="btn-login" onclick="login()">Sign In</button>
				</div>
			</nav>
		</div>
	</header>

	<div class="container">
		<section class="hero">
			<h1>Find your next job</h1>
			<p class="tagline">Search any job title and see what it pays.</p>
			<p id="anon-search-hint" class="results-meta" style="display:none;margin-top:0.75rem"><a href="/login">Sign in</a> <span id="anon-search-text">to search any job. The security list below is open to everyone.</span></p>
			<div id="custom-search-panel" class="hero-search hidden">
				<div class="hero-search-row">
					<input type="text" id="custom-search-input" aria-label="Job title to search for" placeholder="Any job title, e.g. Nurse" onkeydown="if(event.key==='Enter')runCustomSearch()">
					<button id="custom-search-btn" onclick="runCustomSearch()" class="refresh-btn"><span id="custom-search-btn-text">Search</span></button>
					<button id="cancel-search-btn" class="cancel-search-btn hidden" onclick="cancelSearch()">Cancel</button>
				</div>
				<div class="presets" aria-label="Quick searches">
					<button class="preset active" data-action="preset" data-query="">Security</button>
					<button class="preset" data-action="preset" data-query="Software Engineer">Software Engineer</button>
					<button class="preset" data-action="preset" data-query="DevOps Engineer">DevOps Engineer</button>
					<button class="preset" data-action="preset" data-query="Data Scientist">Data Scientist</button>
					<button class="preset" data-action="preset" data-query="Product Manager">Product Manager</button>
					<button class="preset" data-action="preset" data-query="IT Support">IT Support</button>
				</div>
				<label class="chip international"><input type="checkbox" id="include-international" onchange="internationalChanged()">Include international jobs</label>
				<div id="search-status-msg" style="display:none" role="status"></div>
			</div>
		</section>

		<section class="filters-panel" aria-label="Filters">
			<div class="filters-top">
				<input type="text" id="search-input" class="field" aria-label="Filter this list" placeholder="Filter this list by title, company, or location" oninput="userApplyFilters()">
				<button id="filters-toggle" class="btn-reset filters-toggle" aria-expanded="false" aria-controls="filters-body" onclick="toggleFilters()">Filters</button>
			</div>
			<div id="filters-body" class="filters-body">
				<div class="filters-grid">
				<div>
					<select id="filter-category" class="field" aria-label="Category" onchange="userApplyFilters()">
						<option value="">All categories</option>
					</select>
				</div>
				<div>
					<select id="filter-level" class="field" aria-label="Experience level" onchange="userApplyFilters()">
						<option value="">All levels</option>
					</select>
				</div>
				<div>
					<select id="filter-cert" class="field" aria-label="Certification" onchange="userApplyFilters()">
						<option value="">Any certification</option>
					</select>
				</div>
				<div>
					<select id="filter-source" class="field" aria-label="Source" onchange="userApplyFilters()">
						<option value="">All sources</option>
					</select>
				</div>
				<div>
					<select id="filter-min-pay" class="field" aria-label="Minimum pay" title="Jobs whose posted yearly pay reaches this amount" onchange="userApplyFilters()">
						<option value="">Any pay</option>
						<option value="100000">$100k or more</option>
						<option value="125000">$125k or more</option>
						<option value="150000">$150k or more</option>
						<option value="180000">$180k or more</option>
						<option value="200000">$200k or more</option>
						<option value="250000">$250k or more</option>
						<option value="300000">$300k or more</option>
					</select>
				</div>
				<div>
					<input type="text" id="filter-place" class="field" list="places" maxlength="100" autocomplete="off" aria-label="City or state" placeholder="City or state" oninput="userApplyFilters()">
					<datalist id="places"></datalist>
				</div>
				<div>
					<select id="filter-sort" class="field" aria-label="Sort by" onchange="userApplyFilters()">
						<option value="newest">Newest first</option>
						<option value="salary_high">Highest salary</option>
						<option value="salary_low">Lowest salary</option>
						<option value="company">Company A-Z</option>
					</select>
				</div>
				</div>
				<div class="filters-row">
					<label class="chip"><input type="checkbox" id="filter-remote" onchange="userApplyFilters()">Remote</label>
					<label class="chip" id="filter-new-group" style="display:none"><input type="checkbox" id="filter-new" onchange="userApplyFilters()">New since your last visit</label>
					<label class="chip"><input type="checkbox" id="filter-salary-only" onchange="userApplyFilters()">Has salary</label>
					<label class="chip" id="filter-show-excluded-group"><input type="checkbox" id="filter-show-excluded" onchange="userApplyFilters()">Show excluded</label>
					<label class="chip" id="filter-exact-match-group" style="display:none"><input type="checkbox" id="filter-exact-match" onchange="userApplyFilters()">Exact title match</label>
					<input type="text" id="filter-exclude-words" class="field" aria-label="Hide titles containing" placeholder="Hide titles containing, e.g. senior, manager" oninput="userApplyFilters()">
					<button class="btn-reset" onclick="resetFilters()">Reset</button>
				</div>
			</div>
		</section>

		<div class="results-bar">
			<div>
				<h2 id="results-title">Security jobs</h2>
				<p class="results-meta"><strong id="stat-showing">0</strong> of <span id="stat-total">0</span> jobs<span id="results-updated"> &middot; Updated <span id="stat-updated">{{LAST_UPDATED}}</span></span><span id="results-new"></span></p>
			</div>
			<div class="results-actions">
				<button id="close-search-results" class="btn-reset hidden" onclick="closeSearchResults()">Back to security jobs</button>
				<button id="copy-link-btn" class="btn-reset" title="Copy a link to this list with its filters" onclick="copyLink()">Copy link</button>
				<button id="email-alert-btn" class="btn-reset hidden" title="Get an email when new jobs match these filters" onclick="addEmailAlert()">Email me new ones</button>
				<button id="clear-results-btn" class="btn-reset hidden" onclick="clearResultsForUser()">Clear list</button>
				<button id="restore-results-btn" class="btn-reset hidden" onclick="restoreResults()">Restore list</button>
				<button id="refresh-btn" class="refresh-btn quiet hidden" onclick="refreshJobs()">
					<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round">
						<path d="M21 12a9 9 0 0 0-9-9 9.75 9.75 0 0 0-6.74 2.74L3 8"/>
						<path d="M3 3v5h5"/>
						<path d="M3 12a9 9 0 0 0 9 9 9.75 9.75 0 0 0 6.74-2.74L21 16"/>
						<path d="M16 16h5v5"/>
					</svg>
					<span id="refresh-btn-text">Refresh Jobs</span>
				</button>
			</div>
		</div>

		<div id="saved-jobs-panel" class="history-panel hidden">
			<div class="history-header">
				<h2 onclick="toggleSavedJobsPanel()">Saved jobs</h2>
				<div class="history-header-actions">
					<span id="saved-jobs-count" class="auth-hint"></span>
					<button class="btn-reset" onclick="toggleSavedJobsPanel()">Close</button>
				</div>
			</div>
			<div id="saved-stages" class="saved-stages" role="group" aria-label="Show saved jobs by stage"></div>
			<div id="saved-jobs-list" class="history-list">
				<div class="history-empty">Loading...</div>
			</div>
		</div>

		<div id="history-panel" class="history-panel hidden">
			<div class="history-header">
				<h2 onclick="toggleHistoryPanel()">Search history</h2>
				<div class="history-header-actions">
					<button class="btn-sm btn-danger" onclick="clearHistory()">Clear History</button>
					<button class="btn-reset" onclick="toggleHistoryPanel()">Close</button>
				</div>
			</div>
			<div id="history-list" class="history-list">
				<div class="history-empty">Loading...</div>
			</div>
		</div>

		<div id="admin-history-panel" class="history-panel hidden">
			<div class="history-header">
				<h2 onclick="toggleAdminHistoryPanel()">All users' history</h2>
				<div class="history-header-actions">
					<button class="btn-reset" onclick="toggleAdminHistoryPanel()">Close</button>
				</div>
			</div>
			<div id="admin-history-list" class="history-list">
				<div class="history-empty">Loading...</div>
			</div>
		</div>

		<div id="alerts-panel" class="history-panel hidden">
			<div class="history-header">
				<h2>Alerts and schedules</h2>
				<button onclick="toggleAlertsPanel()" class="btn-reset">Close</button>
			</div>

			<div id="email-alerts" class="hidden" style="padding:1rem">
				<h3 style="font-size:1rem;margin-bottom:0.5rem">Email alerts</h3>
				<p id="email-status" style="color:var(--text-secondary);font-size:0.85rem;margin-bottom:0.75rem"></p>
				<div class="email-row">
					<input type="email" id="email-address" class="field" maxlength="254" autocomplete="email" aria-label="Email address" placeholder="you@example.com" onkeydown="if(event.key==='Enter')sendEmailCode()">
					<button onclick="sendEmailCode()" class="refresh-btn quiet">Send code</button>
				</div>
				<div id="email-code-row" class="email-row hidden">
					<input type="text" id="email-code" class="field" maxlength="10" inputmode="numeric" autocomplete="one-time-code" placeholder="6-digit code from the email" onkeydown="if(event.key==='Enter')confirmEmailCode()">
					<button onclick="confirmEmailCode()" class="refresh-btn quiet">Confirm</button>
				</div>
				<div id="email-alerts-list"></div>
			</div>

			<div id="telegram-alerts">
			<div style="padding:1rem">
				<h3 style="font-size:1rem;margin-bottom:0.5rem">Telegram Setup</h3>
				<p style="color:var(--text-secondary);font-size:0.85rem;margin-bottom:0.75rem">Enter your Telegram Bot Token and Chat ID to receive job alerts. <a href="https://core.telegram.org/bots/tutorial" target="_blank" rel="noopener" style="color:var(--accent-primary)">How to create a bot</a></p>
				<div style="display:flex;flex-direction:column;gap:0.5rem;margin-bottom:0.75rem">
					<input type="password" id="tg-bot-token" placeholder="Bot Token (from @BotFather)" style="padding:0.5rem 0.75rem;background:var(--bg-card);border:1px solid var(--border-color);border-radius:6px;color:var(--text-primary);font-size:0.85rem;font-family:'Inter',sans-serif">
					<input type="text" id="tg-chat-id" placeholder="Chat ID (from @userinfobot)" style="padding:0.5rem 0.75rem;background:var(--bg-card);border:1px solid var(--border-color);border-radius:6px;color:var(--text-primary);font-size:0.85rem;font-family:'Inter',sans-serif">
				</div>
				<div style="display:flex;gap:0.5rem;align-items:center;flex-wrap:wrap">
					<button onclick="saveTelegramConfig()" class="refresh-btn" style="font-size:0.85rem">Save</button>
					<button onclick="testTelegram()" class="refresh-btn" style="font-size:0.85rem;background:var(--bg-card);color:var(--accent-primary);border:1px solid var(--accent-primary)">Send Test Message</button>
					<span id="tg-status" style="font-size:0.8rem;color:var(--text-secondary)"></span>
				</div>
			</div>

			<hr style="border-color:var(--border-color);margin:0.5rem 1rem">

			<div style="padding:1rem">
				<h3 style="font-size:1rem;margin-bottom:0.5rem">Scan Schedules</h3>
				<p style="color:var(--text-secondary);font-size:0.85rem;margin-bottom:0.75rem">Schedule automatic scans. Results are sent to your Telegram.</p>

				<div id="schedules-list" style="margin-bottom:1rem"></div>

				<div style="background:var(--bg-card);border:1px solid var(--border-color);border-radius:8px;padding:1rem">
					<h4 style="color:var(--text-primary);margin-bottom:0.75rem">Add Schedule</h4>
					<div style="display:flex;flex-direction:column;gap:0.5rem">
						<input type="text" id="sched-name" placeholder="Schedule name (e.g. Daily OffSec Check)" style="padding:0.5rem 0.75rem;background:var(--bg-primary);border:1px solid var(--border-color);border-radius:6px;color:var(--text-primary);font-size:0.85rem;font-family:'Inter',sans-serif">
						<div style="display:flex;gap:0.5rem;flex-wrap:wrap">
							<select id="sched-type" onchange="onSchedTypeChange()" style="flex:1;min-width:140px;padding:0.5rem;background:var(--bg-primary);border:1px solid var(--border-color);border-radius:6px;color:var(--text-primary);font-size:0.85rem;font-family:'Inter',sans-serif">
								<option value="default">Security jobs</option>
								<option value="custom">Custom Search</option>
							</select>
							<input type="text" id="sched-query" placeholder="Search query..." style="flex:1;min-width:140px;padding:0.5rem;background:var(--bg-primary);border:1px solid var(--border-color);border-radius:6px;color:var(--text-primary);font-size:0.85rem;font-family:'Inter',sans-serif;display:none">
						</div>
						<div style="display:flex;gap:0.5rem;flex-wrap:wrap;align-items:center">
							<select id="sched-frequency" onchange="onSchedFreqChange()" style="min-width:120px;padding:0.5rem;background:var(--bg-primary);border:1px solid var(--border-color);border-radius:6px;color:var(--text-primary);font-size:0.85rem;font-family:'Inter',sans-serif">
								<option value="daily">Daily</option>
								<option value="weekdays">Weekdays</option>
								<option value="weekly">Weekly (Mon)</option>
								<option value="custom">Custom Days</option>
							</select>
							<div id="sched-custom-days" style="display:none;gap:0.25rem;flex-wrap:wrap">
								<label style="font-size:0.75rem;color:var(--text-secondary);cursor:pointer"><input type="checkbox" value="0" class="sched-day-cb"> Sun</label>
								<label style="font-size:0.75rem;color:var(--text-secondary);cursor:pointer"><input type="checkbox" value="1" class="sched-day-cb"> Mon</label>
								<label style="font-size:0.75rem;color:var(--text-secondary);cursor:pointer"><input type="checkbox" value="2" class="sched-day-cb"> Tue</label>
								<label style="font-size:0.75rem;color:var(--text-secondary);cursor:pointer"><input type="checkbox" value="3" class="sched-day-cb"> Wed</label>
								<label style="font-size:0.75rem;color:var(--text-secondary);cursor:pointer"><input type="checkbox" value="4" class="sched-day-cb"> Thu</label>
								<label style="font-size:0.75rem;color:var(--text-secondary);cursor:pointer"><input type="checkbox" value="5" class="sched-day-cb"> Fri</label>
								<label style="font-size:0.75rem;color:var(--text-secondary);cursor:pointer"><input type="checkbox" value="6" class="sched-day-cb"> Sat</label>
							</div>
							<span style="font-size:0.85rem;color:var(--text-secondary)">at</span>
							<input type="time" id="sched-time" value="09:00" style="padding:0.5rem;background:var(--bg-primary);border:1px solid var(--border-color);border-radius:6px;color:var(--text-primary);font-size:0.85rem;font-family:'Inter',sans-serif">
						</div>
						<div style="display:flex;gap:0.5rem;align-items:center">
							<label style="font-size:0.8rem;color:var(--text-secondary);cursor:pointer"><input type="checkbox" id="sched-notify-empty"> Notify even if no results</label>
						</div>
						<button onclick="addSchedule()" class="refresh-btn" style="font-size:0.85rem;align-self:flex-start">Add Schedule</button>
					</div>
				</div>
			</div>
			</div>
		</div>

		<div id="admin-panel" class="admin-panel hidden">
			<h2 onclick="toggleAdminPanel()">Admin</h2>
			<div class="admin-section">
				<h3>Job Sources</h3>
				<div id="sources-list"><p class="auth-hint">Loading...</p></div>
			</div>
			<div class="admin-section">
				<h3>Generate Registration Token</h3>
				<div class="token-form">
					<select id="token-role" class="admin-select">
						<option value="user">Regular User</option>
						<option value="admin">Admin</option>
					</select>
					<select id="token-expiry" class="admin-select">
						<option value="24">24 hours</option>
						<option value="168" selected>7 days</option>
						<option value="720">30 days</option>
					</select>
					<button onclick="generateToken()" class="btn-primary" style="flex:0;padding:0.5rem 1rem;white-space:nowrap">Generate Token</button>
				</div>
				<div id="generated-token" class="generated-token hidden">
					<label>Share this token with the new user:</label>
					<div class="token-display">
						<code id="token-value"></code>
						<button onclick="copyToken()" class="btn-sm">Copy</button>
					</div>
				</div>
			</div>
			<div class="admin-section">
				<h3>Registration Tokens</h3>
				<div id="tokens-list"><p class="auth-hint">Loading...</p></div>
			</div>
			<div class="admin-section">
				<h3>Users</h3>
				<div id="users-list"><p class="auth-hint">Loading...</p></div>
			</div>
		</div>

		<main class="jobs-grid" id="jobs-container">
			<div class="empty-state">
				<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1">
					<circle cx="11" cy="11" r="8"></circle>
					<path d="m21 21-4.35-4.35"></path>
				</svg>
				<h2>Loading jobs...</h2>
			</div>
		</main>

		<footer>
			<p>Powered by <a href="https://github.com/fr4nk3nst1ner/salarysleuth" target="_blank">SalarySleuth</a></p>
		</footer>
	</div>

	<script>
		const allJobs = {{ALL_JOBS}};
		const appConfig = {{APP_CONFIG}};

		function initFilters() {
			const categorySelect = document.getElementById('filter-category');
			const levelSelect = document.getElementById('filter-level');
			const certSelect = document.getElementById('filter-cert');

			if (appConfig.Filters && appConfig.Filters.Categories) {
				Object.entries(appConfig.Filters.Categories).forEach(function(entry) {
					var id = entry[0], cat = entry[1];
					var opt = document.createElement('option');
					opt.value = id;
					opt.textContent = cat.DisplayName || id;
					categorySelect.appendChild(opt);
				});
			}

			if (appConfig.Filters && appConfig.Filters.Levels) {
				Object.entries(appConfig.Filters.Levels).forEach(function(entry) {
					var id = entry[0], level = entry[1];
					var opt = document.createElement('option');
					opt.value = id;
					opt.textContent = level.DisplayName || id;
					levelSelect.appendChild(opt);
				});
			}

			if (appConfig.Filters && appConfig.Filters.Certifications) {
				Object.entries(appConfig.Filters.Certifications).forEach(function(entry) {
					var id = entry[0], cert = entry[1];
					var opt = document.createElement('option');
					opt.value = id;
					opt.textContent = cert.DisplayName || id;
					certSelect.appendChild(opt);
				});
			}

			// Populate source filter from available job data
			var sourceSelect = document.getElementById('filter-source');
			var sources = {};
			allJobs.forEach(function(j) {
				if (j.job.source) sources[j.job.source] = true;
			});
			Object.keys(sources).sort().forEach(function(src) {
				var opt = document.createElement('option');
				opt.value = src;
				opt.textContent = src.charAt(0).toUpperCase() + src.slice(1);
				sourceSelect.appendChild(opt);
			});

			listPlaces();

			// Best paid first. Jobs that post no pay follow instead of being hidden.
			document.getElementById('filter-sort').value = 'salary_high';
		}

	function applyFilters() {
		var filter = readFilters();
		var sortBy = document.getElementById('filter-sort').value;
		var exactMatch = document.getElementById('filter-exact-match').checked;
		var newOnly = document.getElementById('filter-new').checked && !viewingSearchResults;

		var baseJobs = viewingSearchResults ? currentSearchResults : allJobs;

		baseJobs = baseJobs.filter(function(j) { return filter.international || !j.job.international; });
		document.getElementById('stat-total').textContent = groupJobs(baseJobs).length;
		var filtered = baseJobs.filter(function(j) {
			if (exactMatch && viewingSearchResults && currentSearchQuery) {
				var titleLower = (j.job.title || '').toLowerCase();
				if (titleLower.indexOf(currentSearchQuery.toLowerCase()) === -1) return false;
			}
			return matchesFilters(j, filter);
		});

		filtered.sort(function(a, b) {
			switch(sortBy) {
				case 'salary_high':
					return (b.tags.pay_high || 0) - (a.tags.pay_high || 0) || (b.tags.pay_low || 0) - (a.tags.pay_low || 0);
				case 'salary_low':
					return (a.tags.pay_low || Infinity) - (b.tags.pay_low || Infinity) || 0;
				case 'company':
					return a.job.company.localeCompare(b.job.company);
				default:
					return new Date(b.job.first_seen) - new Date(a.job.first_seen);
			}
		});

		var groups = groupJobs(filtered);
		if (newOnly) groups = groups.filter(isNewGroup);
		if (sortBy === 'newest') {
			// A role is as old as its oldest listing, so a new city doesn't make it new.
			groups.sort(function(a, b) { return b.firstSeen - a.firstSeen; });
		}

		updateFilterCount();
		showNewCount();
		rememberFilters();
		renderJobs(groups);
		document.getElementById('stat-showing').textContent = groups.length;
	}

	function updateFilterCount() {
		var on = ['filter-category', 'filter-level', 'filter-cert', 'filter-source', 'filter-min-pay', 'filter-place', 'filter-exclude-words'].filter(function(id) { return document.getElementById(id).value; }).length
			+ ['filter-remote', 'filter-new', 'filter-salary-only', 'filter-show-excluded', 'filter-exact-match'].filter(function(id) { return document.getElementById(id).checked; }).length;
		document.getElementById('filters-toggle').textContent = on ? 'Filters (' + on + ')' : 'Filters';
	}

	function toggleFilters() {
		var open = document.getElementById('filters-body').classList.toggle('open');
		document.getElementById('filters-toggle').setAttribute('aria-expanded', open);
	}

	var filterHistoryTimer = null;

	function userApplyFilters() {
		applyFilters();
		if (!viewingSearchResults) {
			var showing = document.getElementById('stat-showing').textContent;
			// Wait until typing stops, so history gets the filter and not every letter.
			clearTimeout(filterHistoryTimer);
			filterHistoryTimer = setTimeout(function() { saveFilterHistory(parseInt(showing) || 0); }, 1000);
		}
	}

		function postedPay(job) {
			return job.salary_range && job.salary_range !== 'Not Available' ? job.salary_range : '';
		}

	function internationalChanged() {
		applyFilters();
		if (viewingSearchResults && !document.getElementById('custom-search-btn').disabled && document.getElementById('include-international').checked) {
			var statusMsg = document.getElementById('search-status-msg');
			statusMsg.textContent = 'Press Search to look outside the United States too.';
			statusMsg.style.display = 'block';
		}
	}

		// The filters as a link or an email alert keeps them.
		function readFilters() {
			var value = function(id) { return document.getElementById(id).value.trim(); };
			var checked = function(id) { return document.getElementById(id).checked; };
			var filter = {
				q: value('search-input'), category: value('filter-category'), level: value('filter-level'), cert: value('filter-cert'),
				source: value('filter-source'), pay: Number(value('filter-min-pay')) || 0, place: value('filter-place'), hide: value('filter-exclude-words'),
				remote: checked('filter-remote'), salary: checked('filter-salary-only'), excluded: checked('filter-show-excluded'), international: checked('include-international')
			};
			// Category, certification and exclude rules only describe the security list.
			if (viewingSearchResults) { filter.category = filter.cert = ''; filter.excluded = true; }
			return filter;
		}

		// Email alerts use the same rules in filters.go; change both together.
		function matchesFilters(j, f) {
			var title = (j.job.title || '').toLowerCase();
			if (j.job.international && !f.international) return false;
			if (j.tags.is_excluded && !f.excluded) return false;
			if (f.category && j.tags.categories.indexOf(f.category) === -1) return false;
			if (f.cert && j.tags.certifications.indexOf(f.cert) === -1) return false;
			if (f.level && j.tags.level !== f.level) return false;
			if (f.source && j.job.source !== f.source) return false;
			if (f.remote && !j.tags.is_remote) return false;
			if (f.salary && !postedPay(j.job)) return false;
			if (f.pay && !((j.tags.pay_high || 0) >= f.pay)) return false;
			if (f.place && !inPlace(j, f.place)) return false;
			var hidden = (f.hide || '').split(',').some(function(word) {
				word = word.trim().toLowerCase();
				return word && title.indexOf(word) !== -1;
			});
			if (hidden) return false;
			var text = (f.q || '').trim().toLowerCase();
			return !text || [title, (j.job.company || '').toLowerCase(), (j.job.location || '').toLowerCase()].some(function(part) { return part.indexOf(text) !== -1; });
		}

		// One card per role: the same company and title in other places joins it.
		function groupJobs(jobs) {
			var groups = [], byRole = {};
			jobs.forEach(function(j) {
				var words = function(text) { return String(text || '').toLowerCase().replace(/[^\p{L}\p{N}+#]+/gu, ' ').trim(); };
				var key = words(j.job.company) + '|' + words(j.job.title);
				if (key === '|') key = 'id|' + j.job.id;
				var group = Object.prototype.hasOwnProperty.call(byRole, key) ? byRole[key] : null;
				if (!group) {
					group = byRole[key] = { jobs: [], firstSeen: Infinity };
					groups.push(group);
				}
				group.jobs.push(j);
				group.firstSeen = Math.min(group.firstSeen, new Date(j.job.first_seen).getTime() || 0);
			});
			return groups;
		}

		// The listing a card shows: one with pay, and the company's own page over LinkedIn.
		function mainListing(jobs) {
			var score = function(j) { return (postedPay(j.job) ? 2 : 0) + (j.job.source !== 'linkedin' ? 1 : 0); };
			return jobs.reduce(function(best, j) { return score(j) > score(best) ? j : best; });
		}

		var stateNames = {{STATE_NAMES}}; // Lower-case name to code.

		// "Texas" and "TX" mean the state. Anything else is looked for in the location.
		function inPlace(taggedJob, place) {
			var text = place.trim().toLowerCase().replace(/\s+/g, ' ').replace(/d\.c\./g, 'dc');
			if (/^washington,? dc$/.test(text)) text = 'dc';
			if (!text) return true;
			var states = taggedJob.tags.states || [];
			var stateOf = function(name) {
				if (Object.prototype.hasOwnProperty.call(stateNames, name)) return stateNames[name];
				return Object.keys(stateNames).some(function(n) { return stateNames[n] === name.toUpperCase(); }) ? name.toUpperCase() : '';
			};
			var state = stateOf(text);
			if (state) return states.indexOf(state) !== -1;
			var location = String(taggedJob.job.location || '').toLowerCase().replace(/d\.c\./g, 'dc');
			if (location.indexOf(text) !== -1) return true;
			var parts = text.split(/\s*,\s*/); // "Austin, TX" also finds "Austin, Texas".
			state = parts.length === 2 ? stateOf(parts[1]) : '';
			return !!state && !!parts[0] && states.indexOf(state) !== -1 && location.indexOf(parts[0]) !== -1;
		}

		// Suggest the states in the list, then its most common cities.
		function listPlaces() {
			var states = {}, cities = {};
			allJobs.forEach(function(j) {
				(j.tags.states || []).forEach(function(code) { states[code] = true; });
				if (j.job.international) return;
				(String(j.job.location || '').match(/[A-Z][A-Za-z. ]+, [A-Z]{2}(?![A-Za-z])/g) || []).forEach(function(city) {
					if ((j.tags.states || []).indexOf(city.slice(-2)) !== -1) cities[city] = (cities[city] || 0) + 1;
				});
			});
			var names = Object.keys(stateNames).filter(function(name) { return states[stateNames[name]]; }).sort().map(function(name) {
				return name.replace(/\b(?!of\b)[a-z]/g, function(letter) { return letter.toUpperCase(); });
			});
			var top = Object.keys(cities).sort(function(a, b) { return cities[b] - cities[a]; }).slice(0, 60).sort();
			document.getElementById('places').innerHTML = names.concat(top).map(function(name) { return '<option value="' + escapeHtml(name) + '"></option>'; }).join('');
		}

		// Newest job this browser had seen before this visit; 0 on a first visit.
		var seenBefore = startVisit(allJobs, Date.now(), reloadedItself());

		// The page reloads itself every few minutes; that isn't someone visiting.
		function reloadedItself() {
			try {
				var itself = sessionStorage.getItem('reloading') === '1';
				sessionStorage.removeItem('reloading');
				return itself;
			} catch (err) { return false; }
		}

		function startVisit(jobs, now, automatic) {
			try {
				var visit = JSON.parse(localStorage.getItem('visit') || 'null') || {};
				if (automatic) return visit.since || 0;
				// Coming back within half an hour is still the same visit.
				var since = now - (visit.at || 0) > 30 * 60000 ? visit.latest || 0 : visit.since || 0;
				var latest = jobs.reduce(function(max, j) { return Math.max(max, new Date(j.job.first_seen).getTime() || 0); }, visit.latest || 0);
				localStorage.setItem('visit', JSON.stringify({ at: now, since: since, latest: latest }));
				return since;
			} catch (err) { return 0; }
		}

		// Someone returning to a tab left open starts a new visit too.
		var lastActive = Date.now();
		function noteActivity() {
			if (Date.now() - lastActive < 60000) return;
			lastActive = Date.now();
			var since = startVisit(allJobs, lastActive);
			if (since === seenBefore) return;
			seenBefore = since;
			if (!viewingSearchResults && !resultsCleared) applyFilters();
		}
		['pointermove', 'keydown', 'touchstart'].forEach(function(name) { document.addEventListener(name, noteActivity, { passive: true }); });

		function isNewGroup(group) {
			return seenBefore > 0 && group.firstSeen > seenBefore;
		}

		function showNewCount() {
			var line = document.getElementById('results-new');
			var show = seenBefore > 0 && !viewingSearchResults;
			document.getElementById('filter-new-group').style.display = show ? '' : 'none';
			if (!show) { line.textContent = ''; return; }
			var international = document.getElementById('include-international').checked;
			var count = groupJobs(allJobs.filter(function(j) { return !j.tags.is_excluded && (international || !j.job.international); })).filter(isNewGroup).length;
			line.innerHTML = ' &middot; ' + (count ? '<button class="link-btn" data-action="show-new">' + count + ' new since your last visit</button>' : 'Nothing new since your last visit');
		}

		// Filters live after the # in the address, so a link brings them back and
		// the server never sees them.
		var linkFields = {
			q: 'search-input', category: 'filter-category', level: 'filter-level', cert: 'filter-cert', source: 'filter-source',
			pay: 'filter-min-pay', place: 'filter-place', hide: 'filter-exclude-words', sort: 'filter-sort',
			remote: 'filter-remote', salary: 'filter-salary-only', excluded: 'filter-show-excluded', international: 'include-international'
		};
		var linkedSearch = ''; // A job title from a link, until someone searches.

		function filterLink() {
			var parts = new URLSearchParams();
			var search = viewingSearchResults ? currentSearchQuery : linkedSearch;
			if (search) parts.set('job', search);
			Object.keys(linkFields).forEach(function(name) {
				var field = document.getElementById(linkFields[name]);
				var value = field.type === 'checkbox' ? (field.checked ? '1' : '') : field.value.trim();
				if (value && !(name === 'sort' && value === 'salary_high')) parts.set(name, value);
			});
			return parts.toString();
		}

		function rememberFilters() {
			var link = filterLink();
			if (link === location.hash.slice(1)) return;
			// Browsers refuse very frequent changes; the next one catches up.
			try { history.replaceState(null, '', location.pathname + location.search + (link ? '#' + link : '')); } catch (err) {}
		}

		function openLink() {
			var parts = new URLSearchParams(location.hash.slice(1));
			Object.keys(linkFields).forEach(function(name) {
				var field = document.getElementById(linkFields[name]);
				var value = (parts.get(name) || '').slice(0, 200);
				if (field.type === 'checkbox') { field.checked = value === '1'; return; }
				field.value = value || (name === 'sort' ? 'salary_high' : '');
				if (field.tagName === 'SELECT' && field.selectedIndex < 0) field.value = name === 'sort' ? 'salary_high' : ''; // No such choice.
			});
			// Searching takes minutes and is limited, so leave starting it to the person.
			linkedSearch = (parts.get('job') || '').trim().slice(0, 100);
			if (linkedSearch) {
				document.getElementById('custom-search-input').value = linkedSearch;
				var statusMsg = document.getElementById('search-status-msg');
				statusMsg.textContent = 'Press Search to look for "' + linkedSearch + '".';
				statusMsg.style.display = 'block';
			}
			if (filterLink().replace(/^job=[^&]*&?/, '')) document.getElementById('filters-body').classList.add('open');
		}

		function copyLink() {
			rememberFilters();
			var failed = function() { showToast('info', 'Copy the address', 'The address bar holds a link to this list.'); };
			if (!navigator.clipboard) { failed(); return; }
			navigator.clipboard.writeText(location.href).then(function() {
				showToast('success', 'Link copied', 'It opens this list with the same filters.');
			}, failed);
		}

		function renderJobs(groups) {
			var container = document.getElementById('jobs-container');
			
			if (groups.length === 0) {
				container.innerHTML = '<div class="empty-state"><svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1"><rect x="2" y="7" width="20" height="14" rx="2" ry="2"></rect><path d="M16 21V5a2 2 0 0 0-2-2h-4a2 2 0 0 0-2 2v16"></path></svg><h2>No jobs match your filters</h2><p>Try adjusting the filters above</p></div>';
				return;
			}

			container.innerHTML = groups.map(renderJobCard).join('');
		}

		var savedJobIDs = {};

		// List each place of a role, with its own link, and its pay where that differs.
		function renderPlaces(jobs) {
			if (jobs.length < 2) return '';
			var pays = {};
			jobs.forEach(function(j) { pays[postedPay(j.job)] = true; });
			var differs = Object.keys(pays).filter(Boolean).length > 1;
			var sorted = jobs.slice().sort(function(a, b) { return String(a.job.location).localeCompare(String(b.job.location)); });
			return '<details class="job-places"><summary>' + jobs.length + ' listings' + (differs ? ', pay varies' : '') + '</summary><ul>' + sorted.map(function(j) {
				return '<li><a ' + jobLinkAttributes(j.job.url) + ' target="_blank" rel="noopener noreferrer">' + escapeHtml(j.job.location || 'Location not listed') + '</a>' +
					(differs && postedPay(j.job) ? ' ' + escapeHtml(postedPay(j.job)) : '') + '</li>';
			}).join('') + '</ul></details>';
		}

		function renderJobCard(group) {
			var taggedJob = mainListing(group.jobs);
			var job = taggedJob.job;
			var tags = taggedJob.tags;
			
			var days = Math.floor((Date.now() - group.firstSeen) / 86400000);
			var isNew = seenBefore ? isNewGroup(group) : !days;
			var ageHTML = viewingSearchResults || !(days >= 0) || days > 3650 ? '' : '<span class="job-age' + (isNew ? ' new' : '') + '">' + (isNew ? 'New' : days ? days + 'd ago' : 'Today') + '</span>';
			// The exclude rules describe the security list, not a search for another job.
			var isExcluded = tags.is_excluded && !viewingSearchResults;
			// Saving any listing of a role marks its card, and the star removes that one.
			var savedListing = group.jobs.find(function(j) { return savedJobIDs[j.job.id]; });
			var isSaved = !!savedListing;
			var saveJob = (savedListing || taggedJob).job;
			
			var tagsHTML = '';
			tags.categories.forEach(function(cat) {
				var catConfig = appConfig.Filters && appConfig.Filters.Categories && appConfig.Filters.Categories[cat];
				tagsHTML += '<span class="badge badge-category">' + escapeHtml(catConfig && catConfig.DisplayName ? catConfig.DisplayName : cat) + '</span>';
			});
			
			if (tags.level) {
				var levelConfig = appConfig.Filters && appConfig.Filters.Levels && appConfig.Filters.Levels[tags.level];
				tagsHTML += '<span class="badge badge-level">' + escapeHtml(levelConfig && levelConfig.DisplayName ? levelConfig.DisplayName : tags.level) + '</span>';
			}
			
			tags.certifications.forEach(function(cert) {
				var certConfig = appConfig.Filters && appConfig.Filters.Certifications && appConfig.Filters.Certifications[cert];
				tagsHTML += '<span class="badge badge-cert">' + escapeHtml(certConfig && certConfig.DisplayName ? certConfig.DisplayName : cert) + '</span>';
			});
			
			if (tags.is_remote) {
				tagsHTML += '<span class="badge badge-remote">Remote</span>';
			}
			
			if (isExcluded) {
				tagsHTML += '<span class="badge badge-excluded">' + escapeHtml(tags.exclude_reason) + '</span>';
			}

			var salaryHTML = '';
			var posted = postedPay(job);
			salaryHTML = '<div class="salary-info">';
			if (posted) {
				salaryHTML += '<span class="salary-badge posting">' + escapeHtml(posted) + ' <small>posted</small></span>';
			}
			var levelsUrl = 'https://www.levels.fyi/companies/' + encodeURIComponent(job.company.toLowerCase().trim().replace(/\s+/g, '-')) + '/salaries/';
			var levelsLink = '<a href="' + escapeHtml(levelsUrl) + '" target="_blank" rel="noopener" class="levels-link">';
			salaryHTML += '<span class="salary-badge"><small>' + levelsLink + 'Check Levels.fyi</a></small></span>';
			salaryHTML += '</div>';

			var cardClass = 'job-card' + (isExcluded ? ' excluded' : '');

			var saveDataAttr = 'data-jobid="' + escapeHtml(saveJob.id) + '" '
				+ 'data-company="' + escapeHtml(saveJob.company) + '" '
				+ 'data-title="' + escapeHtml(saveJob.title) + '" '
				+ 'data-location="' + escapeHtml(saveJob.location) + '" '
				+ 'data-url="' + escapeHtml(safeJobURL(saveJob.url)) + '" '
				+ 'data-source="' + escapeHtml(saveJob.source) + '" '
				+ 'data-salary="' + escapeHtml(postedPay(saveJob)) + '"';

			var saveBtn = isAuthenticated
				? '<button class="save-btn' + (isSaved ? ' saved' : '') + '" id="save-btn-' + escapeHtml(saveJob.id) + '" data-action="save" ' + saveDataAttr + '>'
					+ saveLabel(saveJob.id)
					+ '</button>'
				: '';

			return '<article class="' + cardClass + '">' +
				'<div class="job-header">' +
					'<h2 class="company-name">' + escapeHtml(job.company) + '</h2>' +
					ageHTML +
				'</div>' +
				'<h3 class="job-title">' + escapeHtml(job.title) + '</h3>' +
				'<div class="job-meta">' +
					'<span><svg xmlns="http://www.w3.org/2000/svg" width="14" height="14" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2"><path d="M21 10c0 7-9 13-9 13s-9-6-9-13a9 9 0 0 1 18 0z"/><circle cx="12" cy="10" r="3"/></svg> ' + escapeHtml(job.location) + '</span>' +
					'<span class="job-source"><svg xmlns="http://www.w3.org/2000/svg" width="14" height="14" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2"><path d="M10 13a5 5 0 0 0 7.54.54l3-3a5 5 0 0 0-7.07-7.07l-1.72 1.71"/><path d="M14 11a5 5 0 0 0-7.54-.54l-3 3a5 5 0 0 0 7.07 7.07l1.71-1.71"/></svg> ' + escapeHtml(job.source) + '</span>' +
				'</div>' +
				renderPlaces(group.jobs) +
				salaryHTML +
				'<div class="job-tags">' + tagsHTML + '</div>' +
				'<div class="job-actions">' +
					'<a ' + jobLinkAttributes(job.url) + ' target="_blank" rel="noopener noreferrer" class="apply-btn">' +
						'Apply ' +
						'<svg xmlns="http://www.w3.org/2000/svg" width="16" height="16" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2"><line x1="7" y1="17" x2="17" y2="7"/><polyline points="7 7 17 7 17 17"/></svg>' +
					'</a>' +
					saveBtn +
				'</div>' +
			'</article>';
		}

		function escapeHtml(text) {
			if (text === null || text === undefined) return '';
			return String(text).replace(/&/g, '&amp;').replace(/</g, '&lt;').replace(/>/g, '&gt;').replace(/"/g, '&quot;').replace(/'/g, '&#39;');
		}

		function safeJobURL(value) {
			if (typeof value !== 'string' || !/^https?:\/\//i.test(value) || /[\u0000-\u0020\u007f]/.test(value)) return '';
			try {
				var url = new URL(value);
				if ((url.protocol !== 'https:' && url.protocol !== 'http:') || url.username || url.password) return '';
				return url.href;
			} catch (_) { return ''; }
		}

		function jobLinkAttributes(value) {
			var url = safeJobURL(value);
			return url ? 'href="' + escapeHtml(url) + '"' : 'aria-disabled="true" tabindex="-1"';
		}

		function handleDashboardAction(event) {
			var button = event.target.closest('[data-action]');
			if (!button) return;
			var data = button.dataset;
			switch (data.action) {
				case 'preset': runPreset(data.query); break;
				case 'show-new': document.getElementById('filter-new').checked = true; userApplyFilters(); break;
				case 'save': toggleSaveJob(button); break;
				case 'unsave': unsaveJob(data.id); break;
				case 'saved-stage': savedStage = data.id; renderSavedJobs(); break;
				case 'delete-token': deleteToken(data.id); break;
				case 'delete-user': deleteUser(data.id); break;
				case 'history': loadHistoryResults(data.id, data.query); break;
				case 'replay': replayFilter(data.filters); break;
				case 'toggle-schedule': toggleSchedule(data.id, data.enabled === 'true'); break;
				case 'delete-email-alert': deleteEmailAlert(data.id); break;
				case 'delete-schedule': deleteSchedule(data.id); break;
				case 'close-toast': closeToast(button.parentElement); break;
				default: return;
			}
			event.preventDefault();
		}
		document.addEventListener('click', handleDashboardAction);
	function resetFilters() {
		document.getElementById('filter-category').value = '';
		document.getElementById('filter-level').value = '';
		document.getElementById('filter-cert').value = '';
		document.getElementById('filter-source').value = '';
		document.getElementById('filter-min-pay').value = '';
		document.getElementById('filter-place').value = '';
		document.getElementById('filter-new').checked = false;
		document.getElementById('filter-sort').value = 'salary_high';
		document.getElementById('filter-remote').checked = false;
		document.getElementById('filter-show-excluded').checked = false;
		document.getElementById('filter-salary-only').checked = false;
		document.getElementById('filter-exact-match').checked = false;
		document.getElementById('filter-exclude-words').value = '';
		var searchInput = document.getElementById('search-input');
		if (searchInput) searchInput.value = '';
		applyFilters();
	}

		initFilters();
		openLink();
		applyFilters();
		window.addEventListener('hashchange', function() { openLink(); applyFilters(); });

		function showToast(type, title, message, duration) {
			duration = duration || 5000;
			var container = document.getElementById('toast-container');
			var toast = document.createElement('div');
			toast.className = 'toast ' + type;
			
			var icons = {
				success: '✓',
				error: '✕',
				warning: '⚠',
				info: 'ℹ'
			};
			
			toast.innerHTML = 
				'<span class="toast-icon">' + icons[type] + '</span>' +
				'<div class="toast-content">' +
					'<div class="toast-title">' + escapeHtml(title) + '</div>' +
					'<div class="toast-message">' + escapeHtml(message) + '</div>' +
				'</div>' +
				'<button class="toast-close" data-action="close-toast">&times;</button>';
			
			container.appendChild(toast);
			
			if (duration > 0) {
				setTimeout(function() { closeToast(toast); }, duration);
			}
			
			return toast;
		}
		
		function closeToast(toast) {
			if (!toast || toast.classList.contains('hiding')) return;
			toast.classList.add('hiding');
			setTimeout(function() { toast.remove(); }, 300);
		}
		
		var refreshPollingInterval = null;
		
		function checkRefreshStatus() {
			fetch('/api/refresh/status', { credentials: 'same-origin' })
				.then(function(res) { return res.json(); })
				.then(function(data) {
					var btn = document.getElementById('refresh-btn');
					var btnText = document.getElementById('refresh-btn-text');
					
					if (data.is_refreshing) {
						btn.disabled = true;
						btn.classList.add('refreshing');
						btnText.textContent = 'Refreshing...';
						if (!refreshPollingInterval) {
							refreshPollingInterval = setInterval(pollRefreshStatus, 5000);
						}
					} else {
						btn.classList.remove('refreshing');
						if (data.can_refresh) {
							btn.disabled = false;
							btnText.textContent = 'Refresh Jobs';
						} else {
							btn.disabled = true;
							btnText.textContent = 'Updated Today';
						}
						if (refreshPollingInterval) {
							clearInterval(refreshPollingInterval);
							refreshPollingInterval = null;
						}
					}
				})
				.catch(function(err) {
					console.error('Error checking refresh status:', err);
				});
		}
		
		function pollRefreshStatus() {
			fetch('/api/refresh/status', { credentials: 'same-origin' })
				.then(function(res) { return res.json(); })
				.then(function(data) {
					if (!data.is_refreshing) {
						clearInterval(refreshPollingInterval);
						refreshPollingInterval = null;
						loadSourceHealth();
						var outcome = scanPresentation(data, 'Refresh');
						showToast(outcome.type, outcome.title, outcome.message, 6000);
						if (data.status === 'success') {
							setTimeout(function() { location.reload(); }, 2000);
						} else {
							checkRefreshStatus();
						}
					}
				})
				.catch(function(err) {
					console.error('Error polling refresh status:', err);
				});
		}
		
		function refreshJobs() {
			var btn = document.getElementById('refresh-btn');
			var btnText = document.getElementById('refresh-btn-text');
			
			btn.disabled = true;
			btn.classList.add('refreshing');
			btnText.textContent = 'Starting...';
			
			fetch('/api/refresh', { method: 'POST', credentials: 'same-origin' })
				.then(function(res) { return res.json().then(function(data) { return { status: res.status, data: data }; }); })
				.then(function(result) {
					var status = result.status;
					var data = result.data;
					
					if (status === 429) {
						btn.classList.remove('refreshing');
						btn.disabled = true;
						btnText.textContent = 'Updated Today';
						showToast('warning', 'Already Updated', data.message, 6000);
					} else if (status === 409) {
						btnText.textContent = 'Refreshing...';
						showToast('info', 'In Progress', data.message, 4000);
						refreshPollingInterval = setInterval(pollRefreshStatus, 5000);
					} else if (data.success) {
						btnText.textContent = 'Refreshing...';
						showToast('info', 'Refresh Started', data.message, 0);
						refreshPollingInterval = setInterval(pollRefreshStatus, 5000);
					} else {
						btn.classList.remove('refreshing');
						btn.disabled = false;
						btnText.textContent = 'Refresh Jobs';
						showToast('error', 'Error', data.message || 'Failed to start refresh', 5000);
					}
				})
				.catch(function(err) {
					btn.classList.remove('refreshing');
					btn.disabled = false;
					btnText.textContent = 'Refresh Jobs';
					showToast('error', 'Connection Error', 'Could not connect to server. Please try again.', 5000);
				});
		}
		
		var isAuthenticated = false;
		var publicSearch = false, openSignup = false, alertsAllowed = true, emailAlertsOn = false;
		var currentUser = null;
		var currentRole = null;
		var viewingSearchResults = false;
		var currentSearchResults = [];
		var currentSearchQuery = '';
		var resultsCleared = false;
		var lastPartialShown = '';
		var searchPollingInterval = null;
		var activeSearchRunID = null;
		var latestSearchRunID = null; // Kept when a newer search fails to start.
		var searchRequestSequence = 0;

		function checkAuth() {
			fetch('/api/auth/check', { credentials: 'same-origin' })
				.then(function(res) { return res.json(); })
				.then(function(data) {
					isAuthenticated = data.authenticated;
					publicSearch = !!data.public_search;
					openSignup = !!data.open_signup;
					alertsAllowed = data.alerts !== false;
					emailAlertsOn = !!data.email_alerts;
					currentUser = data.username || null;
					currentRole = data.role || null;
					updateAuthUI();
				})
				.catch(function() {
					isAuthenticated = false;
					currentUser = null;
					currentRole = null;
					updateAuthUI();
				});
		}

		function updateAuthUI() {
			var customSearchPanel = document.getElementById('custom-search-panel');
			var refreshBtn = document.getElementById('refresh-btn');
			var adminPanelBtn = document.getElementById('admin-panel-btn');
			var adminHistoryBtn = document.getElementById('admin-history-btn');
			var historyBtn = document.getElementById('history-btn');
			var savedJobsBtn = document.getElementById('saved-jobs-btn');
			var alertsBtn = document.getElementById('alerts-btn');
			var userInfo = document.getElementById('user-info');
			var userDisplay = document.getElementById('user-display');
			var anonActions = document.getElementById('anon-actions');

			var clearResultsBtn = document.getElementById('clear-results-btn');
			var restoreResultsBtn = document.getElementById('restore-results-btn');
			if (isAuthenticated) {
				customSearchPanel.classList.remove('hidden');
				historyBtn.classList.remove('hidden');
				savedJobsBtn.classList.remove('hidden');
				alertsBtn.classList.toggle('hidden', !alertsAllowed && !emailAlertsOn);
				document.getElementById('telegram-alerts').classList.toggle('hidden', !alertsAllowed);
				document.getElementById('email-alerts').classList.toggle('hidden', !emailAlertsOn);
				showEmailAlertButton();
				if (!resultsCleared) clearResultsBtn.classList.remove('hidden');
				userInfo.style.display = '';
				userDisplay.textContent = currentUser + ' (' + currentRole + ')';
				anonActions.style.display = 'none';
				document.getElementById('anon-search-hint').style.display = 'none';
				loadSavedJobIDs();
				checkActiveSearch();

				if (currentRole === 'admin') {
					refreshBtn.classList.remove('hidden');
					adminPanelBtn.classList.remove('hidden');
					adminHistoryBtn.classList.remove('hidden');
					checkRefreshStatus();
				} else {
					refreshBtn.classList.add('hidden');
					adminPanelBtn.classList.add('hidden');
					adminHistoryBtn.classList.add('hidden');
				}
			} else {
				customSearchPanel.classList.toggle('hidden', !publicSearch);
				document.getElementById('anon-search-text').textContent = (openSignup ? 'or create a free account ' : '')
					+ (publicSearch ? 'to save jobs, keep your searches and run more of them.' : 'to search any job. The security list below is open to everyone.');
				if (publicSearch) checkActiveSearch();
				refreshBtn.classList.add('hidden');
				adminPanelBtn.classList.add('hidden');
				adminHistoryBtn.classList.add('hidden');
				historyBtn.classList.add('hidden');
				savedJobsBtn.classList.add('hidden');
				alertsBtn.classList.add('hidden');
				showEmailAlertButton();
				clearResultsBtn.classList.add('hidden');
				restoreResultsBtn.classList.add('hidden');
				userInfo.style.display = 'none';
				anonActions.style.display = '';
				document.getElementById('anon-search-hint').style.display = '';
			}
		}

		function login() { window.location.href = '/login'; }

		function logout() {
			window.location.href = '/logout';
		}

		// --- Custom Search ---

		function checkActiveSearch() {
			var sequence = searchRequestSequence;
			fetch('/api/search/status', { credentials: 'same-origin' })
				.then(function(res) { return res.json(); })
				.then(function(data) {
					if (sequence !== searchRequestSequence) return;
					activeSearchRunID = latestSearchRunID = data.run_id || null;
					if (data.is_searching) {
						rememberClosedSearch(null); // It is open again.
						var btn = document.getElementById('custom-search-btn');
						var btnText = document.getElementById('custom-search-btn-text');
						var cancelBtn = document.getElementById('cancel-search-btn');
						var statusMsg = document.getElementById('search-status-msg');
						var input = document.getElementById('custom-search-input');
						btn.disabled = true;
						btn.classList.add('refreshing');
						btnText.textContent = 'Searching...';
						cancelBtn.classList.remove('hidden');
						statusMsg.style.display = 'block';
						statusMsg.textContent = data.message || ('Searching for: ' + data.query + '...');
						if (data.query) input.value = data.query;
						if (data.international) document.getElementById('include-international').checked = true;

						var partials = data.results || [];
						if (partials.length > 0) {
							showSearchResults(partials, data.query);
						} else {
							var container = document.getElementById('jobs-container');
							container.innerHTML = '<div class="empty-state"><div class="searching-spinner"></div><h2>Searching for "' + escapeHtml(data.query) + '"</h2><p>Search in progress. This page reconnected to the running search.</p></div>';
							document.getElementById('stat-showing').textContent = '0';
							viewingSearchResults = true;
							currentSearchQuery = data.query || '';
							document.getElementById('close-search-results').classList.remove('hidden');
							document.getElementById('filter-exact-match-group').style.display = '';
							toggleSearchFilters(true);
						}

						if (!searchPollingInterval) {
							searchPollingInterval = setInterval(pollSearchStatus, 4000);
						}
					} else if (data.query && !wasSearchClosed(data.run_id)) {
						showSearchCompletion(data, false);
					}
				})
				.catch(function() {});
		}

		function runPreset(query) {
			if (!query) {
				document.getElementById('custom-search-input').value = '';
				if (viewingSearchResults) closeSearchResults();
				return;
			}
			if (!document.getElementById('custom-search-btn').disabled) document.getElementById('custom-search-input').value = query;
			runCustomSearch();
		}

		function runCustomSearch() {
			if (document.getElementById('custom-search-btn').disabled) {
				showToast('info', 'Search Running', 'Cancel the current search before starting another.');
				return;
			}
			var input = document.getElementById('custom-search-input');
			var query = input.value.trim();
			if (query.length < 3) {
				showToast('warning', 'Too Short', 'Search query must be at least 3 characters');
				return;
			}
			linkedSearch = '';
			var sequence = ++searchRequestSequence;
			activeSearchRunID = null;
			if (searchPollingInterval) { clearInterval(searchPollingInterval); searchPollingInterval = null; }
			var btn = document.getElementById('custom-search-btn');
			var btnText = document.getElementById('custom-search-btn-text');
			var cancelBtn = document.getElementById('cancel-search-btn');
			var statusMsg = document.getElementById('search-status-msg');
			btn.disabled = true;
			btn.classList.add('refreshing');
			btnText.textContent = 'Searching...';
			cancelBtn.classList.remove('hidden');
			statusMsg.style.display = 'block';
			statusMsg.textContent = 'Searching for: ' + query + '...';

			var container = document.getElementById('jobs-container');
			container.innerHTML = '<div class="empty-state"><div class="searching-spinner"></div><h2>Searching for "' + escapeHtml(query) + '"</h2><p>Scanning LinkedIn, Greenhouse, Lever and Ashby. This may take a few minutes (5 min timeout).</p></div>';
			document.getElementById('stat-showing').textContent = '0';
			viewingSearchResults = true;
			currentSearchResults = [];
			currentSearchQuery = query;
			lastPartialShown = '';
			document.getElementById('close-search-results').classList.remove('hidden');
			document.getElementById('filter-exact-match-group').style.display = '';
			toggleSearchFilters(true);

			fetch('/api/search', {
				method: 'POST',
				credentials: 'same-origin',
				headers: { 'Content-Type': 'application/json' },
				body: JSON.stringify({ query: query, international: document.getElementById('include-international').checked })
			})
			.then(function(res) { return res.json().then(function(d) { return { status: res.status, data: d }; }); })
			.then(function(result) {
				if (sequence !== searchRequestSequence) {
					if (!viewingSearchResults && result.data.run_id) { // Closed while starting.
						latestSearchRunID = result.data.run_id;
						rememberClosedSearch(latestSearchRunID);
					}
					return;
				}
				if (result.data.success && result.data.run_id) {
					activeSearchRunID = latestSearchRunID = result.data.run_id;
					if (!searchPollingInterval) {
						searchPollingInterval = setInterval(pollSearchStatus, 4000);
					}
					if (result.data.cached) setTimeout(pollSearchStatus, 300); // Recent results are ready at once.
				} else {
					searchRefused(result.data.error || result.data.message || 'Search failed');
				}
			})
			.catch(function() {
				if (sequence !== searchRequestSequence) return;
				searchRefused('Connection error. Please try again.');
			});
		}

		// Go back to the default list and say why, instead of waiting for nothing.
		function searchRefused(reason) {
			closeSearchResults();
			var statusMsg = document.getElementById('search-status-msg');
			statusMsg.textContent = reason;
			statusMsg.style.display = 'block';
		}

		function cancelSearch() {
			var runID = activeSearchRunID, sequence = searchRequestSequence;
			if (!runID) return;
			fetch('/api/search/cancel', { method: 'POST', credentials: 'same-origin', headers: { 'Content-Type': 'application/json' }, body: JSON.stringify({ run_id: runID }) })
				.then(function(res) { return res.json(); })
				.then(function(data) {
					if (sequence !== searchRequestSequence || runID !== activeSearchRunID) return;
					document.getElementById('search-status-msg').textContent = data.success ? 'Canceling search; keeping useful results...' : (data.error || data.message);
					if (!searchPollingInterval) searchPollingInterval = setInterval(pollSearchStatus, 4000);
					pollSearchStatus();
				})
				.catch(function() { showToast('error', 'Error', 'Failed to cancel search'); });
		}

		function resetSearchUI() {
			var btn = document.getElementById('custom-search-btn');
			var btnText = document.getElementById('custom-search-btn-text');
			var cancelBtn = document.getElementById('cancel-search-btn');
			btn.disabled = false;
			btn.classList.remove('refreshing');
			btnText.textContent = 'Search';
			cancelBtn.classList.add('hidden');
		}

		// Remember a closed search, so reloading doesn't bring its results back.
		function rememberClosedSearch(runID) {
			try { localStorage.setItem('closedSearch', runID || ''); } catch (err) {}
		}
		function wasSearchClosed(runID) {
			try { return !!runID && localStorage.getItem('closedSearch') === runID; } catch (err) { return false; }
		}

		function loadSourceHealth() {
			return fetch('/api/admin/sources', { credentials: 'same-origin' })
				.then(alertReply)
				.then(renderSourceHealth)
				.catch(function(err) { showLoadFailure('sources-list', err); });
		}

		function renderSourceHealth(sources) {
			var labels = { success: 'OK', partial: 'Incomplete', failed: 'Failed', canceled: 'Canceled' };
			var names = Object.keys(sources || {}).sort();
			document.getElementById('sources-list').innerHTML = names.map(function(name) {
				var source = sources[name];
				var ok = source.status === 'success';
				var last = new Date(source.last_success);
				var text = '<strong>' + escapeHtml(name) + '</strong>: <span class="' + (ok ? 'source-ok' : 'source-problem') + '">' + escapeHtml(labels[source.status] || 'Unknown') + '</span>';
				text += last.getFullYear() > 1 ? ', last complete scan ' + escapeHtml(last.toLocaleString()) : ', no complete scan yet';
				if (!ok) text += '. Its saved jobs are kept and may be out of date.';
				var boards = function(removed) {
					return (source.warnings || []).filter(function(w) { return (w.code === 'board_removed') === removed; }).map(function(w) { return w.board; });
				};
				var list = function(title, found) {
					return found.length ? '<details><summary>' + title + ' (' + found.length + ')</summary>' + escapeHtml(found.join(', ')) + '</details>' : '';
				};
				return '<div class="source-row">' + text + list('Company boards not found', boards(false)) + list('Companies no longer scanned, saved jobs kept', boards(true)) + '</div>';
			}).join('') || '<p class="auth-hint">No scan recorded yet.</p>';
		}

		function scanPresentation(data, kind) {
			var status = data.status || 'unknown';
			var labels = { success: 'Complete', partial: 'Partial', failed: 'Failed', canceled: 'Canceled', unknown: 'Outcome Unavailable' };
			return {
				title: kind + ' ' + (labels[status] || 'Incomplete'),
				type: status === 'success' ? 'success' : (status === 'failed' ? 'error' : 'info'),
				message: data.message || data.source_summary || 'Coverage could not be confirmed; saved jobs retained.'
			};
		}

		// notify is false when a page load finds a search that had already ended.
		function showSearchCompletion(data, notify) {
			if (data.international && !notify) document.getElementById('include-international').checked = true;
			var results = data.results || [];
			var outcome = scanPresentation(data, 'Search');
			var statusMsg = document.getElementById('search-status-msg');
			statusMsg.style.display = 'block';
			statusMsg.textContent = outcome.title + ': ' + results.length + (results.length === 1 ? ' job' : ' jobs') + ' for "' + data.query + '".' + (data.status === 'success' ? '' : ' ' + (data.source_summary || data.error || outcome.message));
			if (data.limited) statusMsg.textContent += ' Showing the first ' + data.limited + ' per site; try a more exact title.';
			if (results.length > 0) {
				showSearchResults(results, data.query);
			} else if (!notify) {
				rememberClosedSearch(data.run_id); // Leave the default jobs in place and say this once.
			} else {
				var title = data.status === 'success' ? 'No results' : outcome.title;
				document.getElementById('jobs-container').innerHTML = '<div class="empty-state"><h2>' + escapeHtml(title) + '</h2><p>' + escapeHtml(data.error || outcome.message) + '</p><p>Try another search or return to default jobs.</p></div>';
			}
			if (notify) showToast(outcome.type, outcome.title, statusMsg.textContent);
		}

		function pollSearchStatus() {
			var runID = activeSearchRunID, sequence = searchRequestSequence;
			if (!runID) return;
			fetch('/api/search/status?run_id=' + encodeURIComponent(runID), { credentials: 'same-origin' })
				.then(function(res) { return res.json(); })
				.then(function(data) {
					if (sequence !== searchRequestSequence || runID !== activeSearchRunID) return;
					if (data.error && !data.run_id) {
						clearInterval(searchPollingInterval); searchPollingInterval = null;
						resetSearchUI();
						document.getElementById('search-status-msg').textContent = data.error;
						return;
					}
					if (data.run_id !== runID) return;
					var statusMsg = document.getElementById('search-status-msg');
					if (data.is_searching) {
						var failed = Object.keys(data.sources || {}).filter(function(name) { return data.sources[name].status !== 'success'; });
						statusMsg.textContent = data.message + failed.map(function(name) { return ' ' + name + ': ' + data.sources[name].status + '.'; }).join('');
						var partialResults = data.results || [];
						var pc = partialResults.length;
						var shown = pc + '/' + partialResults.filter(function(j) { return postedPay(j.job); }).length;
						if (pc > 0 && shown !== lastPartialShown) {
							lastPartialShown = shown;
							showSearchResults(partialResults, data.query);
						}
						return;
					}
					clearInterval(searchPollingInterval);
					searchPollingInterval = null;
					resetSearchUI();
					showSearchCompletion(data, true);
				})
				.catch(function() {});
		}

		function showSearchResults(results, query) {
			viewingSearchResults = true;
			currentSearchResults = results;
			currentSearchQuery = query || '';
			document.getElementById('close-search-results').classList.remove('hidden');
			document.getElementById('filter-exact-match-group').style.display = '';
			toggleSearchFilters(true);
			applyFilters();
		}

		function closeSearchResults() {
			linkedSearch = '';
			rememberClosedSearch(latestSearchRunID);
			searchRequestSequence++;
			activeSearchRunID = null;
			if (searchPollingInterval) { clearInterval(searchPollingInterval); searchPollingInterval = null; }
			resetSearchUI();
			viewingSearchResults = false;
			currentSearchResults = [];
			currentSearchQuery = '';
			document.getElementById('close-search-results').classList.add('hidden');
			document.getElementById('search-status-msg').style.display = 'none';
			document.getElementById('filter-exact-match').checked = false;
			document.getElementById('filter-exact-match-group').style.display = 'none';
			toggleSearchFilters(false);
			document.getElementById('filter-category').value = '';
			document.getElementById('filter-cert').value = '';
			applyFilters();
		}

		var salaryOnlyBeforeSearch = null;

		// Category, certification and exclude rules only describe the security list.
		function toggleSearchFilters(isSearch) {
			['filter-category', 'filter-cert', 'filter-show-excluded'].forEach(function(id) {
				document.getElementById(id).parentElement.style.display = isSearch ? 'none' : '';
			});
			var salaryOnly = document.getElementById('filter-salary-only');
			if (isSearch && salaryOnlyBeforeSearch === null) {
				// Many postings list no salary, so a new search starts by showing them all.
				salaryOnlyBeforeSearch = salaryOnly.checked;
				salaryOnly.checked = false;
			} else if (!isSearch && salaryOnlyBeforeSearch !== null) {
				salaryOnly.checked = salaryOnlyBeforeSearch;
				salaryOnlyBeforeSearch = null;
			}
			document.getElementById('results-title').textContent = isSearch ? 'Results for "' + currentSearchQuery + '"' : 'Security jobs';
			document.getElementById('results-updated').style.display = isSearch ? 'none' : '';
			showEmailAlertButton();
			document.querySelectorAll('.preset').forEach(function(button) {
				button.classList.toggle('active', isSearch ? button.dataset.query.toLowerCase() === currentSearchQuery.toLowerCase() : !button.dataset.query);
			});
		}

		function clearResultsForUser() {
			resultsCleared = true;
			var container = document.getElementById('jobs-container');
			container.innerHTML = '<div class="empty-state"><h2>List cleared</h2><p>Search for any job above, or choose Restore list to bring these back.</p></div>';
			document.getElementById('stat-showing').textContent = '0';
			document.getElementById('clear-results-btn').classList.add('hidden');
			var restoreBtn = document.getElementById('restore-results-btn');
			if (restoreBtn) restoreBtn.classList.remove('hidden');
		}

		function restoreResults() {
			resultsCleared = false;
			document.getElementById('clear-results-btn').classList.remove('hidden');
			var restoreBtn = document.getElementById('restore-results-btn');
			if (restoreBtn) restoreBtn.classList.add('hidden');
			applyFilters();
		}

		// --- Saved Jobs ---

		var savedJobs = [], savedStage = 'all';
		var stageNames = { '': 'Saved', applied: 'Applied', interviewing: 'Interviewing', offer: 'Offer', rejected: 'Rejected' };

		function setSavedJobs(jobs) {
			savedJobs = jobs;
			savedJobIDs = {};
			jobs.forEach(function(job) { savedJobIDs[job.job_id] = job.stage || 'saved'; });
		}

		function saveLabel(jobId) {
			var stage = savedJobIDs[jobId];
			return stage ? '&#9733; ' + (stageNames[stage] || 'Saved') : '&#9734; Save';
		}

		function showSaveState(jobId) {
			var button = document.getElementById('save-btn-' + jobId);
			if (!button) return;
			button.classList.toggle('saved', !!savedJobIDs[jobId]);
			button.innerHTML = saveLabel(jobId);
		}

		function loadSavedJobIDs() {
			fetch('/api/saved', { credentials: 'same-origin' })
				.then(alertReply)
				.then(function(data) {
					setSavedJobs(data.jobs || []);
					if (!viewingSearchResults) {
						applyFilters();
					}
				})
				.catch(function(err) { alertFailed('Saved jobs unavailable', err); });
		}

		function toggleSaveJob(btn) {
			var jobId = btn.getAttribute('data-jobid');
			if (savedJobIDs[jobId]) { unsaveJob(jobId); return; }
			var payload = {
				job_id: jobId,
				company: btn.getAttribute('data-company'),
				title: btn.getAttribute('data-title'),
				location: btn.getAttribute('data-location'),
				url: btn.getAttribute('data-url'),
				source: btn.getAttribute('data-source'),
				salary: btn.getAttribute('data-salary')
			};
			fetch('/api/saved', {
				method: 'POST',
				credentials: 'same-origin',
				headers: { 'Content-Type': 'application/json' },
				body: JSON.stringify(payload)
			})
			.then(alertReply)
			.then(function(data) {
				payload.saved_at = new Date().toISOString();
				savedChanged(jobId, [payload].concat(savedJobs));
				showToast('success', 'Saved', 'Job added to your saved list');
			})
			.catch(function(err) { alertFailed('Job not saved', err); });
		}

		// Show a change to the saved list on the job's card and in an open panel.
		function savedChanged(jobId, jobs) {
			setSavedJobs(jobs);
			showSaveState(jobId);
			if (!document.getElementById('saved-jobs-panel').classList.contains('hidden')) renderSavedJobs();
		}

		// Panels share one spot above the job list, so open one at a time.
		function revealPanel(panel) {
			document.querySelectorAll('.history-panel, .admin-panel').forEach(function(other) { other.classList.add('hidden'); });
			panel.classList.remove('hidden');
			panel.scrollIntoView({ block: 'start' });
		}

		function toggleSavedJobsPanel() {
			var panel = document.getElementById('saved-jobs-panel');
			if (panel.classList.contains('hidden')) {
				revealPanel(panel);
				loadSavedJobsList();
			} else {
				panel.classList.add('hidden');
			}
		}

		function loadSavedJobsList() {
			fetch('/api/saved', { credentials: 'same-origin' })
				.then(alertReply)
				.then(function(data) {
					setSavedJobs(data.jobs || []);
					renderSavedJobs();
				})
				.catch(function(err) {
					document.getElementById('saved-jobs-count').textContent = '';
					document.getElementById('saved-stages').innerHTML = '';
					showLoadFailure('saved-jobs-list', err);
				});
		}

		function renderSavedJobs() {
			var counts = {};
			savedJobs.forEach(function(job) { counts[job.stage || ''] = (counts[job.stage || ''] || 0) + 1; });
			if (savedStage !== 'all' && !counts[savedStage]) savedStage = 'all';
			var stages = Object.keys(stageNames).filter(function(stage) { return counts[stage]; });
			document.getElementById('saved-jobs-count').textContent = savedJobs.length + ' in total';
			document.getElementById('saved-stages').innerHTML = stages.length < 2 ? '' : ['all'].concat(stages).map(function(stage) {
				var on = stage === savedStage;
				return '<button class="preset' + (on ? ' active' : '') + '" aria-pressed="' + on + '" data-action="saved-stage" data-id="' + stage + '">' +
					(stage === 'all' ? 'All ' + savedJobs.length : stageNames[stage] + ' ' + counts[stage]) + '</button>';
			}).join('');
			var typing = document.activeElement, draft = typing && typing.dataset && typing.dataset.field === 'note' ? { id: typing.dataset.id, text: typing.value, at: typing.selectionStart } : null;
			renderSavedJobsList(savedStage === 'all' ? savedJobs : savedJobs.filter(function(job) { return (job.stage || '') === savedStage; }));
			// Redrawing must not drop a note someone is still typing.
			var note = draft && Array.from(document.querySelectorAll('#saved-jobs-list [data-field=note]')).find(function(field) { return field.dataset.id === draft.id; });
			if (note) { note.value = draft.text; note.focus({ preventScroll: true }); note.setSelectionRange(draft.at, draft.at); }
		}

		function updateSavedJob(field) {
			var jobId = field.dataset.id;
			var change = { job_id: jobId };
			change[field.dataset.field] = field.value;
			// Keep the text now, so changing a stage right after typing doesn't redraw the old note.
			var saved = savedJobs.find(function(job) { return job.job_id === jobId; }) || {};
			var before = saved[field.dataset.field];
			saved[field.dataset.field] = field.value;
			fetch('/api/saved', {
				method: 'PATCH',
				credentials: 'same-origin',
				headers: { 'Content-Type': 'application/json' },
				body: JSON.stringify(change)
			})
			.then(alertReply)
			.then(function(updated) {
				if (field.dataset.field === 'note') { showToast('success', 'Note saved', 'Your note was saved', 2000); return; }
				savedChanged(jobId, savedJobs.map(function(job) {
					return job.job_id === jobId ? Object.assign({}, job, { stage: updated.stage || '', stage_at: updated.stage_at }) : job;
				}));
			})
			.catch(function(err) {
				alertFailed('Change not saved', err);
				saved[field.dataset.field] = before; // Leaving the note again tries again.
				if (field.dataset.field === 'stage') loadSavedJobsList(); // Show the stage it still has.
			});
		}
		document.addEventListener('change', function(event) {
			if (event.target.dataset && event.target.dataset.field === 'stage') updateSavedJob(event.target);
		});
		document.addEventListener('focusout', function(event) {
			var data = event.target.dataset || {};
			if (data.field !== 'note') return;
			var job = savedJobs.find(function(j) { return j.job_id === data.id; });
			if (job && event.target.value !== (job.note || '')) updateSavedJob(event.target);
		});

		function renderSavedJobsList(jobs) {
			var container = document.getElementById('saved-jobs-list');
			if (!jobs.length) {
				container.innerHTML = '<div class="history-empty">No saved jobs yet. Click the &#9734; Save button on any job card to save it here.</div>';
				return;
			}

			var html = '';
			jobs.forEach(function(job) {
				var salaryHtml = job.salary ? '<span style="color:var(--accent-primary);font-family:JetBrains Mono,monospace;font-size:0.75rem">💰 ' + escapeHtml(job.salary) + '</span>' : '';
				var savedTime = formatHistoryTime(job.saved_at);
				html += '<div class="saved-job-card">' +
					'<div class="saved-job-header">' +
						'<div>' +
							'<div class="saved-job-company">' + escapeHtml(job.company) + '</div>' +
							'<div class="saved-job-title">' + escapeHtml(job.title) + '</div>' +
						'</div>' +
					'</div>' +
					'<div class="saved-job-meta">' +
						'<span>' + escapeHtml(job.location) + '</span>' +
						'<span>' + escapeHtml(job.source) + '</span>' +
						'<span>Saved ' + savedTime + '</span>' +
						(job.stage && job.stage_at ? '<span>' + escapeHtml(stageNames[job.stage] || job.stage) + ' ' + formatHistoryTime(job.stage_at) + '</span>' : '') +
					'</div>' +
					(salaryHtml ? '<div style="margin-bottom:0.5rem">' + salaryHtml + '</div>' : '') +
					'<textarea class="field saved-job-note" maxlength="2000" rows="1" placeholder="Notes, e.g. who you spoke to" aria-label="Notes for ' + escapeHtml(job.title) + '" data-field="note" data-id="' + escapeHtml(job.job_id) + '">' + escapeHtml(job.note) + '</textarea>' +
					'<div class="saved-job-actions">' +
						'<select class="field" aria-label="Stage of ' + escapeHtml(job.title) + '" data-field="stage" data-id="' + escapeHtml(job.job_id) + '">' +
							Object.keys(stageNames).map(function(stage) { return '<option value="' + stage + '"' + (stage === (job.stage || '') ? ' selected' : '') + '>' + stageNames[stage] + '</option>'; }).join('') +
						'</select>' +
						'<a ' + jobLinkAttributes(job.url) + ' target="_blank" rel="noopener noreferrer" class="btn-sm" style="text-decoration:none">View Listing</a>' +
						'<button class="btn-sm btn-danger" data-action="unsave" data-id="' + escapeHtml(job.job_id) + '">Remove</button>' +
					'</div>' +
				'</div>';
			});
			container.innerHTML = html;
		}

		function unsaveJob(jobId) {
			var job = savedJobs.find(function(j) { return j.job_id === jobId; });
			if (job && (job.note || job.stage) && !confirm('Remove this job, with its stage and note?')) return;
			fetch('/api/saved', {
				method: 'DELETE',
				credentials: 'same-origin',
				headers: { 'Content-Type': 'application/json' },
				body: JSON.stringify({ job_id: jobId })
			})
			.then(alertReply)
			.then(function(data) {
				if (!data.success) throw new Error(data.message);
				savedChanged(jobId, savedJobs.filter(function(j) { return j.job_id !== jobId; }));
				showToast('info', 'Removed', 'Job removed from saved list');
			})
			.catch(function(err) { alertFailed('Job not removed', err); });
		}

		// --- Admin Panel ---

		function toggleAdminPanel() {
			var panel = document.getElementById('admin-panel');
			if (panel.classList.contains('hidden')) {
				revealPanel(panel);
				loadAdminData();
			} else {
				panel.classList.add('hidden');
			}
		}

		function generateToken() {
			var role = document.getElementById('token-role').value;
			var expiry = parseInt(document.getElementById('token-expiry').value);
			fetch('/api/admin/tokens', {
				method: 'POST',
				credentials: 'same-origin',
				headers: { 'Content-Type': 'application/json' },
				body: JSON.stringify({ role: role, expires_in_hours: expiry })
			})
			.then(function(res) { return res.json(); })
			.then(function(data) {
				if (data.token) {
					document.getElementById('token-value').textContent = data.token;
					document.getElementById('generated-token').classList.remove('hidden');
					showToast('success', 'Token Generated', 'Registration token created for ' + role + ' role');
					loadAdminData();
				} else {
					showToast('error', 'Error', data.error || 'Failed to generate token');
				}
			});
		}

		function copyToken() {
			var t = document.getElementById('token-value').textContent;
			navigator.clipboard.writeText(t).then(function() {
				showToast('success', 'Copied', 'Token copied to clipboard');
			});
		}

		function loadAdminData() {
			loadSourceHealth();
			fetch('/api/admin/tokens', { credentials: 'same-origin' })
				.then(alertReply)
				.then(function(tokens) { renderTokens(tokens || []); })
				.catch(function(err) { showLoadFailure('tokens-list', err); });
			fetch('/api/admin/users', { credentials: 'same-origin' })
				.then(alertReply)
				.then(function(users) { renderUsers(users || []); })
				.catch(function(err) { showLoadFailure('users-list', err); });
		}

		function renderTokens(tokens) {
			var c = document.getElementById('tokens-list');
			if (!tokens.length) { c.innerHTML = '<p class="auth-hint">No registration tokens</p>'; return; }
			var h = '<table class="admin-table"><thead><tr><th>Token</th><th>Role</th><th>Created By</th><th>Expires</th><th>Status</th><th></th></tr></thead><tbody>';
			tokens.forEach(function(t) {
				var st = t.used ? '<span class="badge-status-used">Used' + (t.used_by ? ' by ' + escapeHtml(t.used_by) : '') + '</span>'
					: t.expired ? '<span class="badge-status-expired">Expired</span>'
					: '<span class="badge-status-active">Active</span>';
				var rc = t.role === 'admin' ? 'badge-role-admin' : 'badge-role-user';
				h += '<tr><td><code>' + escapeHtml(t.token.substring(0,12)) + '...</code></td>'
					+ '<td><span class="' + rc + '">' + escapeHtml(t.role) + '</span></td>'
					+ '<td>' + escapeHtml(t.created_by) + '</td>'
					+ '<td>' + new Date(t.expires_at).toLocaleDateString() + '</td>'
					+ '<td>' + st + '</td>'
					+ '<td><button class="btn-sm btn-danger" data-action="delete-token" data-id="' + escapeHtml(t.token) + '">Del</button></td></tr>';
			});
			c.innerHTML = h + '</tbody></table>';
		}

		function renderUsers(users) {
			var c = document.getElementById('users-list');
			if (!users.length) { c.innerHTML = '<p class="auth-hint">No users</p>'; return; }
			var h = '<table class="admin-table"><thead><tr><th>Username</th><th>Role</th><th>Created</th><th>By</th><th></th></tr></thead><tbody>';
			users.forEach(function(u) {
				var rc = u.role === 'admin' ? 'badge-role-admin' : 'badge-role-user';
				var del = u.username === currentUser ? '' : '<button class="btn-sm btn-danger" data-action="delete-user" data-id="' + escapeHtml(u.username) + '">Del</button>';
				h += '<tr><td>' + escapeHtml(u.username) + '</td>'
					+ '<td><span class="' + rc + '">' + escapeHtml(u.role) + '</span></td>'
					+ '<td>' + new Date(u.created_at).toLocaleDateString() + '</td>'
					+ '<td>' + escapeHtml(u.created_by) + '</td>'
					+ '<td>' + del + '</td></tr>';
			});
			c.innerHTML = h + '</tbody></table>';
		}

		function deleteToken(token) {
			if (!confirm('Delete this registration token?')) return;
			fetch('/api/admin/tokens', { method: 'DELETE', credentials: 'same-origin',
				headers: { 'Content-Type': 'application/json' }, body: JSON.stringify({ token: token })
			}).then(alertReply).then(function() { showToast('success', 'Deleted', 'Token removed'); loadAdminData(); })
			.catch(function(err) { alertFailed('Token not deleted', err); });
		}

		function deleteUser(username) {
			if (!confirm('Delete user "' + username + '"?')) return;
			fetch('/api/admin/users', { method: 'DELETE', credentials: 'same-origin',
				headers: { 'Content-Type': 'application/json' }, body: JSON.stringify({ username: username })
			}).then(function(res) { return res.json(); }).then(function(data) {
				if (data.error) { showToast('error', 'Error', data.error); }
				else { showToast('success', 'Deleted', 'User removed'); loadAdminData(); }
			});
		}

		// --- Search History ---

		var lastSavedFilterKey = '';

		var historyFailureShown = false;

		function saveFilterHistory(resultCount) {
			if (!isAuthenticated) return;
			var filters = {
				category: document.getElementById('filter-category').value,
				level: document.getElementById('filter-level').value,
				certification: document.getElementById('filter-cert').value,
				sort: document.getElementById('filter-sort').value,
				remote_only: document.getElementById('filter-remote').checked,
				show_excluded: document.getElementById('filter-show-excluded').checked,
				salary_only: document.getElementById('filter-salary-only').checked,
				exclude_words: document.getElementById('filter-exclude-words').value.trim(),
				source: document.getElementById('filter-source').value,
				min_pay: document.getElementById('filter-min-pay').value,
				place: document.getElementById('filter-place').value.trim(),
				search_text: document.getElementById('search-input') ? document.getElementById('search-input').value.trim() : ''
			};

			var key = JSON.stringify(filters);
			if (key === lastSavedFilterKey) return;
			lastSavedFilterKey = key;

			fetch('/api/history', {
				method: 'POST',
				credentials: 'same-origin',
				headers: { 'Content-Type': 'application/json' },
				body: JSON.stringify({
					type: 'filter',
					filters: filters,
					result_count: resultCount
				})
			}).then(alertReply).catch(function(err) {
				// Filters change often, so say this once per visit.
				if (historyFailureShown) return;
				historyFailureShown = true;
				alertFailed('Search history not saved', err);
			});
		}

		function saveCustomSearchHistory(query, resultCount) {
			if (!isAuthenticated) return;
			fetch('/api/history', {
				method: 'POST',
				credentials: 'same-origin',
				headers: { 'Content-Type': 'application/json' },
				body: JSON.stringify({
					type: 'custom_search',
					query: query,
					result_count: resultCount
				})
			}).catch(function() {});
		}

		function toggleHistoryPanel() {
			var panel = document.getElementById('history-panel');
			if (panel.classList.contains('hidden')) {
				revealPanel(panel);
				loadHistory();
			} else {
				panel.classList.add('hidden');
			}
		}

		function toggleAdminHistoryPanel() {
			var panel = document.getElementById('admin-history-panel');
			if (panel.classList.contains('hidden')) {
				revealPanel(panel);
				loadAdminHistoryData();
			} else {
				panel.classList.add('hidden');
			}
		}

		function loadHistory() {
			fetch('/api/history', { credentials: 'same-origin' })
				.then(alertReply)
				.then(function(data) {
					renderHistory(data.entries || [], 'history-list', false);
				})
				.catch(function(err) {
					showLoadFailure('history-list', err);
				});
		}

		function loadAdminHistoryData() {
			fetch('/api/admin/history', { credentials: 'same-origin' })
				.then(alertReply)
				.then(function(data) {
					renderAdminHistory(data);
				})
				.catch(function(err) {
					showLoadFailure('admin-history-list', err);
				});
		}

		function renderHistory(entries, containerId, showUsername) {
			var container = document.getElementById(containerId);
			if (!entries || entries.length === 0) {
				container.innerHTML = '<div class="history-empty">No search history yet. Your searches will appear here.</div>';
				return;
			}

			var html = '';
			entries.forEach(function(entry) {
				html += renderHistoryEntry(entry, showUsername);
			});
			container.innerHTML = html;
		}

		function renderAdminHistory(allHistory) {
			var container = document.getElementById('admin-history-list');
			if (!allHistory || Object.keys(allHistory).length === 0) {
				container.innerHTML = '<div class="history-empty">No search history from any users.</div>';
				return;
			}

			var html = '';
			Object.keys(allHistory).sort().forEach(function(username) {
				var entries = allHistory[username];
				if (!entries) {
					html += '<div class="admin-history-user">' + escapeHtml(username) + '</div><div class="history-empty">This history file is damaged or unreadable. It was left unchanged.</div>';
					return;
				}
				html += '<div class="admin-history-user">' + escapeHtml(username) + ' (' + entries.length + ' entries)</div>';
				entries.forEach(function(entry) {
					html += renderHistoryEntry(entry, false);
				});
			});
			container.innerHTML = html;
		}

		function renderHistoryEntry(entry, showUsername) {
			var isCustomSearch = entry.type === 'custom_search';
			var iconClass = isCustomSearch ? 'search-type' : 'filter-type';
			var iconChar = isCustomSearch ? '&#128269;' : '&#9881;';

			var summary = '';
			if (isCustomSearch) {
				summary = 'Searched: <strong>' + escapeHtml(entry.query) + '</strong>';
			} else {
				var parts = [];
				var f = entry.filters || {};
				if (f.category) {
					var catConf = appConfig.Filters && appConfig.Filters.Categories && appConfig.Filters.Categories[f.category];
					parts.push(escapeHtml(catConf && catConf.DisplayName ? catConf.DisplayName : f.category));
				}
				if (f.level) {
					var lvlConf = appConfig.Filters && appConfig.Filters.Levels && appConfig.Filters.Levels[f.level];
					parts.push(escapeHtml(lvlConf && lvlConf.DisplayName ? lvlConf.DisplayName : f.level));
				}
				if (f.certification) {
					var certConf = appConfig.Filters && appConfig.Filters.Certifications && appConfig.Filters.Certifications[f.certification];
					parts.push(escapeHtml(certConf && certConf.DisplayName ? certConf.DisplayName : f.certification));
				}
				if (f.search_text) {
					parts.push('"' + escapeHtml(f.search_text) + '"');
				}
				if (f.place) parts.push(escapeHtml(f.place));
				if (f.min_pay) parts.push('$' + Math.round(Number(f.min_pay) / 1000) + 'k or more');
				if (f.source) parts.push(escapeHtml(f.source));
				if (f.exclude_words) parts.push('without ' + escapeHtml(f.exclude_words));
				if (f.remote_only) parts.push('Remote');
				if (f.salary_only) parts.push('With Salary');
				if (f.show_excluded) parts.push('Inc. Excluded');
				summary = parts.length > 0 ? 'Filtered: ' + parts.join(', ') : 'Applied filters';
			}

			var timeStr = formatHistoryTime(entry.timestamp);
			var hasResults = isCustomSearch && entry.results_file && entry.result_count > 0;
			var clickable = hasResults ? ' history-clickable' : '';
			var action = hasResults ? ' data-action="history" data-id="' + escapeHtml(entry.id) + '" data-query="' + escapeHtml(entry.query) + '"' : '';

			return '<div class="history-entry' + clickable + '"' + action + '>' +
				'<div class="history-icon ' + iconClass + '">' + iconChar + '</div>' +
				'<div class="history-details">' +
					'<div class="history-summary">' + summary + '</div>' +
					'<div class="history-meta">' +
						'<span>' + timeStr + '</span>' +
						(hasResults ? '<span class="history-view-hint">Click to view results</span>' : '') +
					'</div>' +
				'</div>' +
				'<div class="history-result-count">' + escapeHtml(entry.result_count) + ' results</div>' +
				(isCustomSearch ? '' : '<button class="history-replay" data-action="replay" data-filters="' + escapeHtml(JSON.stringify(entry.filters || {})) + '">Replay</button>') +
			'</div>';
		}

		function formatHistoryTime(ts) {
			var d = new Date(ts);
			var now = new Date();
			var diffMs = now - d;
			var diffMins = Math.floor(diffMs / 60000);
			if (diffMins < 1) return 'Just now';
			if (diffMins < 60) return diffMins + 'm ago';
			var diffHrs = Math.floor(diffMins / 60);
			if (diffHrs < 24) return diffHrs + 'h ago';
			var diffDays = Math.floor(diffHrs / 24);
			if (diffDays < 7) return diffDays + 'd ago';
			return d.toLocaleDateString();
		}

		function replayFilter(filtersJson) {
			var f = JSON.parse(filtersJson);
			document.getElementById('filter-category').value = f.category || '';
			document.getElementById('filter-level').value = f.level || '';
			document.getElementById('filter-cert').value = f.certification || '';
			document.getElementById('filter-sort').value = f.sort || 'newest';
			document.getElementById('filter-remote').checked = !!f.remote_only;
			document.getElementById('filter-show-excluded').checked = !!f.show_excluded;
			document.getElementById('filter-salary-only').checked = !!f.salary_only;
			document.getElementById('filter-exclude-words').value = f.exclude_words || '';
			document.getElementById('filter-source').value = f.source || '';
			document.getElementById('filter-min-pay').value = f.min_pay || '';
			document.getElementById('filter-place').value = f.place || '';
			document.getElementById('filter-new').checked = false;
			var searchInput = document.getElementById('search-input');
			if (searchInput) searchInput.value = f.search_text || '';
			if (viewingSearchResults) closeSearchResults();
			applyFilters();
			document.getElementById('history-panel').classList.add('hidden');
			showToast('success', 'Filters Applied', 'Replayed your saved search filters');
		}

		function clearHistory() {
			if (!confirm('Clear all your search history?')) return;
			fetch('/api/history/clear', {
				method: 'POST',
				credentials: 'same-origin'
			})
			.then(alertReply)
			.then(function(data) {
				document.getElementById('history-list').innerHTML = '<div class="history-empty">No search history yet. Your searches will appear here.</div>';
				showToast('success', 'History Cleared', 'Your search history has been cleared');
			})
			.catch(function(err) { alertFailed('History not cleared', err); });
		}

		function loadHistoryResults(entryId, query) {
			showToast('info', 'Loading', 'Loading results for "' + query + '"...');
			fetch('/api/history/results/' + entryId, { credentials: 'same-origin' })
				.then(alertReply)
				.then(function(data) {
					var results = data.results || [];
					if (results.length === 0) {
						showToast('warning', 'No Results', 'No stored results found for this search');
						return;
					}
					document.getElementById('history-panel').classList.add('hidden');
					var statusMsg = document.getElementById('search-status-msg');
					statusMsg.style.display = 'block';
					statusMsg.textContent = 'Showing ' + results.length + ' saved results for "' + query + '" (from history)';
					showSearchResults(results, query);
					showToast('success', 'Loaded', 'Showing ' + results.length + ' results for "' + query + '"');
				})
				.catch(function(err) { alertFailed('Results not loaded', err); });
		}

		// --- Alerts & Schedules ---

		function toggleAlertsPanel() {
			var panel = document.getElementById('alerts-panel');
			if (panel.classList.contains('hidden')) {
				revealPanel(panel);
				if (emailAlertsOn) loadEmailAlerts();
				if (alertsAllowed) loadAlertsConfig();
			} else {
				panel.classList.add('hidden');
			}
		}

		// Alerts cover the security list, which is scanned daily; a search is not.
		function showEmailAlertButton() {
			document.getElementById('email-alert-btn').classList.toggle('hidden', !isAuthenticated || !emailAlertsOn || viewingSearchResults);
		}

		function callEmailAlerts(method, body) {
			return fetch('/api/alerts/email', {
				method: method,
				credentials: 'same-origin',
				headers: { 'Content-Type': 'application/json' },
				body: body ? JSON.stringify(body) : undefined
			}).then(alertReply).then(function(data) { renderEmailAlerts(data); return data; });
		}

		function loadEmailAlerts() {
			callEmailAlerts('GET').catch(function(err) { showLoadFailure('email-alerts-list', err); });
		}

		function addEmailAlert() {
			callEmailAlerts('POST', { filter: readFilters() }).then(function(data) {
				if (data.address) { showToast('success', 'Alert added', 'New matches go to ' + data.address + ', at most once a day.'); return; }
				revealPanel(document.getElementById('alerts-panel'));
				if (alertsAllowed) loadAlertsConfig();
				showToast('info', 'Alert added', 'Add your email address to start getting it.');
			}).catch(function(err) { alertFailed('Alert not added', err); });
		}

		function sendEmailCode() {
			callEmailAlerts('POST', { address: document.getElementById('email-address').value.trim() }).then(function(data) {
				document.getElementById('email-code').focus();
				showToast('info', 'Code sent', 'Enter the code sent to ' + data.pending + '.');
			}).catch(function(err) { alertFailed('Code not sent', err); });
		}

		function confirmEmailCode() {
			var code = document.getElementById('email-code').value.trim();
			if (!code) { showToast('warning', 'No code', 'Enter the code from the email.'); return; }
			callEmailAlerts('POST', { code: code }).then(function(data) {
				document.getElementById('email-code').value = '';
				document.getElementById('email-address').value = '';
				showToast('success', 'Address confirmed', 'Alerts go to ' + data.address + '.');
			}).catch(function(err) { alertFailed('Address not confirmed', err); });
		}

		function deleteEmailAlert(id) {
			callEmailAlerts('DELETE', { id: id }).catch(function(err) { alertFailed('Alert not removed', err); });
		}

		function renderEmailAlerts(data) {
			var alerts = data.alerts || [];
			document.getElementById('email-status').textContent = data.address ? 'Alerts go to ' + data.address + ', at most once a day.'
				: alerts.length ? 'Your alerts start once you confirm an address.' : 'Get an email when new jobs match your filters, at most once a day.';
			document.getElementById('email-code-row').classList.toggle('hidden', !data.pending);
			document.getElementById('email-code').setAttribute('aria-label', 'Code sent to ' + (data.pending || 'your address'));
			document.getElementById('email-address').placeholder = data.address ? 'Change address' : 'you@example.com';
			document.getElementById('email-alerts-list').innerHTML = alerts.map(function(alert) {
				return '<div class="email-alert"><span>' + escapeHtml(alert.name) + '</span>' +
					'<button class="btn-sm btn-danger" data-action="delete-email-alert" data-id="' + escapeHtml(alert.id) + '">Remove</button></div>';
			}).join('') || '<p style="color:var(--text-secondary);font-size:0.85rem">No alerts yet. Set the filters above the list, then choose Email me new ones.</p>';
		}

		function loadAlertsConfig() {
			fetch('/api/alerts/config', { credentials: 'same-origin' })
				.then(function(res) { return res.json().then(function(data) {
					if (!res.ok || data.error) { throw new Error(data.error || 'Cannot load alert settings'); }
					return data;
				}); })
				.then(function(data) {
					var tg = data.telegram || {};
					var status = document.getElementById('tg-status');
					if (tg.verified) {
						status.textContent = '✅ Verified & Active';
						status.style.color = 'var(--accent-primary)';
					} else if (tg.has_token) {
						status.textContent = '⚠️ Not verified — send a test message';
						status.style.color = 'var(--warning)';
					} else {
						status.textContent = '';
					}
					if (tg.has_token) {
						document.getElementById('tg-bot-token').placeholder = '••••••• (saved — enter new to change)';
					}
					if (tg.has_chatid) {
						document.getElementById('tg-chat-id').placeholder = '••••••• (saved — enter new to change)';
					}
					renderSchedules(data.schedules || []);
				})
				.catch(function(err) {
					document.getElementById('tg-status').textContent = err.message || 'Cannot load alert settings';
					showToast('error', 'Settings unavailable', err.message || 'Cannot load alert settings');
				});
		}

		function saveTelegramConfig() {
			var token = document.getElementById('tg-bot-token').value.trim();
			var chatId = document.getElementById('tg-chat-id').value.trim();
			if (!token && !chatId) {
				showToast('warning', 'Missing Info', 'Enter at least a bot token or chat ID');
				return;
			}
			var body = { enabled: true };
			if (token) body.bot_token = token;
			if (chatId) body.chat_id = chatId;
			fetch('/api/alerts/config', {
				method: 'POST', credentials: 'same-origin',
				headers: { 'Content-Type': 'application/json' },
				body: JSON.stringify(body)
			})
			.then(function(res) { return res.json(); })
			.then(function(data) {
				if (data.success) {
					showToast('success', 'Saved', 'Telegram config saved. Send a test message to verify.');
					document.getElementById('tg-bot-token').value = '';
					document.getElementById('tg-chat-id').value = '';
					loadAlertsConfig();
				} else {
					showToast('error', 'Error', data.error || 'Failed to save');
				}
			});
		}

		function testTelegram() {
			var status = document.getElementById('tg-status');
			status.textContent = 'Sending test...';
			status.style.color = 'var(--text-secondary)';
			fetch('/api/alerts/telegram/test', {
				method: 'POST', credentials: 'same-origin'
			})
			.then(function(res) { return res.json(); })
			.then(function(data) {
				if (data.success) {
					showToast('success', 'Test Sent', data.message);
					loadAlertsConfig();
				} else {
					showToast('error', 'Test Failed', data.error);
					status.textContent = '❌ ' + (data.error || 'Test failed');
					status.style.color = 'var(--danger)';
				}
			});
		}

		function onSchedTypeChange() {
			var type = document.getElementById('sched-type').value;
			document.getElementById('sched-query').style.display = type === 'custom' ? '' : 'none';
		}

		function onSchedFreqChange() {
			var freq = document.getElementById('sched-frequency').value;
			document.getElementById('sched-custom-days').style.display = freq === 'custom' ? 'flex' : 'none';
		}

		function alertReply(res) {
			return res.json().catch(function() { return {}; }).then(function(data) {
				if (!res.ok || (data && data.error)) { throw new Error((data && data.error) || 'Request failed'); }
				return data;
			});
		}

		function showLoadFailure(id, err) {
			document.getElementById(id).innerHTML = '<div class="history-empty">' + escapeHtml((err && err.message) || 'Failed to load') + '</div>';
		}

		function alertFailed(title, err) {
			showToast('error', title, (err && err.message) || 'Request failed');
		}

		function addSchedule() {
			var name = document.getElementById('sched-name').value.trim();
			var type = document.getElementById('sched-type').value;
			var query = document.getElementById('sched-query').value.trim();
			var freq = document.getElementById('sched-frequency').value;
			var timeParts = document.getElementById('sched-time').value.split(':');
			var hour = parseInt(timeParts[0], 10), minute = parseInt(timeParts[1], 10); // Midnight is 0.
			var notifyEmpty = document.getElementById('sched-notify-empty').checked;

			if (!name) { showToast('warning', 'Missing', 'Enter a schedule name'); return; }
			if (type === 'custom' && !query) { showToast('warning', 'Missing', 'Enter a search query'); return; }
			if (isNaN(hour) || isNaN(minute)) { showToast('warning', 'Missing', 'Enter a time'); return; }

			var days = [];
			if (freq === 'custom') {
				var cbs = document.querySelectorAll('.sched-day-cb:checked');
				cbs.forEach(function(cb) { days.push(parseInt(cb.value)); });
				if (days.length === 0) { showToast('warning', 'Missing', 'Select at least one day'); return; }
			}

			var body = {
				name: name,
				type: type,
				query: type === 'custom' ? query : '',
				schedule: freq,
				days: days,
				hour: hour,
				minute: minute,
				enabled: true,
				notify_empty: notifyEmpty
			};

			fetch('/api/alerts/schedules', {
				method: 'POST', credentials: 'same-origin',
				headers: { 'Content-Type': 'application/json' },
				body: JSON.stringify(body)
			})
			.then(alertReply)
			.then(function(data) {
				showToast('success', 'Added', 'Schedule created');
				document.getElementById('sched-name').value = '';
				document.getElementById('sched-query').value = '';
				renderSchedules(data.schedules || []);
			})
			.catch(function(err) { alertFailed('Schedule not added', err); });
		}

		function renderSchedules(schedules) {
			var container = document.getElementById('schedules-list');
			if (!schedules || schedules.length === 0) {
				container.innerHTML = '<p style="color:var(--text-secondary);font-size:0.85rem;font-style:italic">No schedules yet. Add one below.</p>';
				return;
			}
			var dayNames = ['Sun','Mon','Tue','Wed','Thu','Fri','Sat'];
			var html = '';
			schedules.forEach(function(s) {
				var timeStr = (s.hour < 10 ? '0' : '') + s.hour + ':' + (s.minute < 10 ? '0' : '') + s.minute;
				var freqStr = s.schedule;
				if (s.schedule === 'custom' && s.days) {
					freqStr = s.days.map(function(d) { return dayNames[d]; }).join(', ');
				} else if (s.schedule === 'weekly') {
					freqStr = 'Mondays';
				}
				var typeLabel = s.type === 'default' ? '🛡️ OffSec' : '🔍 ' + escapeHtml(s.query);
				var statusIcon = s.enabled ? '🟢' : '🔴';
				var lastInfo = '';
				if (s.last_run) {
					var ago = formatHistoryTime(s.last_run);
					lastInfo = '<span style="font-size:0.75rem;color:var(--text-secondary)">Last: ' + ago + (s.last_result ? ' — ' + escapeHtml(s.last_result) : '') + '</span>';
				}

				html += '<div style="display:flex;justify-content:space-between;align-items:center;padding:0.6rem 0.75rem;background:var(--bg-card);border:1px solid var(--border-color);border-radius:6px;margin-bottom:0.5rem">';
				html += '<div style="flex:1">';
				html += '<div style="font-weight:600;font-size:0.9rem;color:var(--text-primary)">' + statusIcon + ' ' + escapeHtml(s.name) + '</div>';
				html += '<div style="font-size:0.8rem;color:var(--text-secondary)">' + typeLabel + ' · ' + escapeHtml(freqStr) + ' at ' + escapeHtml(timeStr) + '</div>';
				if (lastInfo) html += '<div>' + lastInfo + '</div>';
				html += '</div>';
				html += '<div style="display:flex;gap:0.4rem">';
				html += '<button data-action="toggle-schedule" data-id="' + escapeHtml(s.id) + '" data-enabled="' + !s.enabled + '" class="btn-login" style="padding:0.2rem 0.5rem;font-size:0.75rem">' + (s.enabled ? 'Disable' : 'Enable') + '</button>';
				html += '<button data-action="delete-schedule" data-id="' + escapeHtml(s.id) + '" class="btn-login" style="padding:0.2rem 0.5rem;font-size:0.75rem;border-color:var(--danger);color:var(--danger)">Delete</button>';
				html += '</div>';
				html += '</div>';
			});
			container.innerHTML = html;
		}

		function toggleSchedule(id, enabled) {
			fetch('/api/alerts/schedules', { credentials: 'same-origin' })
				.then(alertReply)
				.then(function(schedules) {
					var sched = null;
					(schedules || []).forEach(function(s) { if (s.id === id) sched = s; });
					if (!sched) throw new Error('Schedule not found; reload the page');
					sched.enabled = enabled;
					return fetch('/api/alerts/schedules', {
						method: 'POST', credentials: 'same-origin',
						headers: { 'Content-Type': 'application/json' },
						body: JSON.stringify(sched)
					});
				})
				.then(alertReply)
				.then(function(data) {
					renderSchedules(data.schedules || []);
					showToast('success', 'Updated', 'Schedule ' + (enabled ? 'enabled' : 'disabled'));
				})
				.catch(function(err) { alertFailed('Schedule not ' + (enabled ? 'enabled' : 'disabled'), err); });
		}

		function deleteSchedule(id) {
			if (!confirm('Delete this schedule?')) return;
			fetch('/api/alerts/schedules/delete', {
				method: 'POST', credentials: 'same-origin',
				headers: { 'Content-Type': 'application/json' },
				body: JSON.stringify({ id: id })
			})
			.then(alertReply)
			.then(function(data) {
				renderSchedules(data.schedules || []);
				showToast('success', 'Deleted', 'Schedule removed');
			})
			.catch(function(err) { alertFailed('Schedule not deleted', err); });
		}

		checkAuth();

		setInterval(function() {
			// Not while a panel is open: a note or a form could be half written.
			var busy = document.querySelector('.history-panel:not(.hidden), .admin-panel:not(.hidden)');
			if (!searchPollingInterval && !viewingSearchResults && !busy) {
				try { sessionStorage.setItem('reloading', '1'); } catch (err) {}
				location.reload();
			}
		}, 5 * 60 * 1000);
	</script>
</body>
</html>`

	// Replace placeholders
	html = strings.NewReplacer("{{LAST_UPDATED}}", lastUpdatedStr, "{{ALL_JOBS}}", jobsStr, "{{APP_CONFIG}}", configStr, "{{STATE_NAMES}}", string(statesJSON)).Replace(html)

	return html
}
