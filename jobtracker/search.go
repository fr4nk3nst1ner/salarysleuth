package main

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"net/http"
	"strings"
	"sync"
	"time"
)

const (
	maxSearchWorkers     = 3
	maxUserSearchWorkers = 2 // One current run plus one canceled run finishing cleanup.
	maxRetainedSearches  = 100
	searchRetention      = 30 * time.Minute
)

type searchRun struct {
	id, owner, query           string
	accountCreatedAt           time.Time
	done                       chan struct{}
	ctx                        context.Context
	cancel                     context.CancelFunc
	started, finished          time.Time
	running, canceled, revoked bool
	results                    []TaggedJob
	sources                    map[string]SourceHealth
}

type searchRegistry struct {
	mu      sync.Mutex
	runs    map[string]*searchRun
	current map[string]string
}

func newSearchRegistry() *searchRegistry {
	return &searchRegistry{runs: make(map[string]*searchRun), current: make(map[string]string)}
}

var searches = newSearchRegistry()
var customSearchSource = scanSource

func (s *searchRegistry) prune(now time.Time) {
	for id, run := range s.runs {
		if !run.running && (run.revoked || now.Sub(run.finished) > searchRetention) {
			delete(s.runs, id)
			if s.current[run.owner] == id {
				delete(s.current, run.owner)
			}
		}
	}
	for len(s.runs) >= maxRetainedSearches {
		var oldest *searchRun
		for _, run := range s.runs {
			if !run.running && (oldest == nil || run.finished.Before(oldest.finished)) {
				oldest = run
			}
		}
		if oldest == nil {
			break
		}
		delete(s.runs, oldest.id)
		if s.current[oldest.owner] == oldest.id {
			delete(s.current, oldest.owner)
		}
	}
}

func (s *searchRegistry) start(owner, query string) (*searchRun, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.prune(time.Now())
	active, own := 0, 0
	for _, run := range s.runs {
		if run.running {
			active++
			if run.owner == owner {
				own++
			}
		}
	}
	if active >= maxSearchWorkers || own >= maxUserSearchWorkers {
		return nil, fmt.Errorf("Search capacity reached; wait for current or canceled runs to finish")
	}
	if previous := s.runs[s.current[owner]]; previous != nil && previous.running {
		previous.canceled = true
		previous.cancel()
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	id := generateEntryID()
	for s.runs[id] != nil {
		id = generateEntryID()
	}
	run := &searchRun{id: id, owner: owner, query: query, done: make(chan struct{}), ctx: ctx, cancel: cancel, started: time.Now(), running: true, sources: make(map[string]SourceHealth)}
	s.runs[id], s.current[owner] = run, id
	return run, nil
}

func (s *searchRegistry) addSource(id string, outcome sourceOutcome, jobs []TaggedJob) {
	s.mu.Lock()
	defer s.mu.Unlock()
	run := s.runs[id]
	if run == nil || !run.running || run.revoked {
		return
	}
	run.sources[outcome.Source] = SourceHealth{Status: outcome.Status, LastAttempt: time.Now(), Warnings: outcome.Warnings}
	run.results = append(run.results, jobs...)
}

func (s *searchRegistry) finish(id string) ([]TaggedJob, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	run := s.runs[id]
	if run == nil || !run.running {
		return nil, false
	}
	run.running, run.finished = false, time.Now()
	run.canceled = run.canceled || run.ctx.Err() == context.Canceled
	run.cancel()
	if run.revoked {
		delete(s.runs, id)
		return nil, false
	}
	return append([]TaggedJob(nil), run.results...), !run.canceled
}

func (s *searchRegistry) cancelRun(owner, id string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	run := s.runs[id]
	if run == nil || run.owner != owner || run.revoked {
		return false
	}
	if run.running {
		run.canceled = true
		run.cancel()
	}
	return true
}

// Revoked workers retain their capacity slot until they actually finish.
func (s *searchRegistry) revokeOwner(owner string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.current, owner)
	for id, run := range s.runs {
		if run.owner != owner {
			continue
		}
		run.revoked, run.canceled = true, true
		run.cancel()
		if !run.running {
			delete(s.runs, id)
		}
	}
}

func (s *searchRegistry) revokeRun(id string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if run := s.runs[id]; run != nil {
		run.revoked = true
		run.canceled = true
		run.cancel()
	}
}

func (s *searchRegistry) snapshot(owner, id string) (map[string]interface{}, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.prune(time.Now())
	explicit := id != ""
	if id == "" {
		id = s.current[owner]
	}
	run := s.runs[id]
	if run == nil {
		return map[string]interface{}{"run_id": "", "status": "idle", "is_searching": false, "query": "", "results": []TaggedJob{}}, !explicit
	}
	if run.owner != owner || run.revoked {
		return nil, false
	}
	results := append([]TaggedJob(nil), run.results...)
	health := make(map[string]SourceHealth, len(run.sources))
	for source, state := range run.sources {
		state.Warnings = append([]sourceWarning(nil), state.Warnings...)
		health[source] = state
	}
	status := scanStatus(health, len(results))
	if run.running {
		status = "running"
	} else if run.canceled {
		status = "canceled"
	} else if status == "unknown" {
		status = "failed"
	}
	response := map[string]interface{}{
		"run_id": run.id, "status": status, "is_searching": run.running, "query": run.query,
		"results": results, "count": len(results), "sources": health, "source_summary": sourceSummary(JobStore{Sources: health}),
	}
	if run.running {
		response["partial_count"], response["partial_results"] = len(results), results
		response["message"] = fmt.Sprintf("Searching for: %s... Found %d jobs so far, waiting for more sources...", run.query, len(results))
	}
	if status == "canceled" {
		response["cancelled"] = true
		response["message"] = "Search was canceled; useful results retained"
	}
	if !run.running && status != "success" && status != "canceled" && len(results) == 0 {
		response["error"] = "Incomplete search; source coverage failed and saved jobs are unchanged"
	}
	return response, true
}

func executeCustomSearch(run *searchRun) {
	defer close(run.done)
	cfg, err := LoadConfig()
	if err != nil {
		cfg = getDefaultConfig()
	}
	var workers sync.WaitGroup
	for _, source := range scanSources {
		workers.Add(1)
		go func(source string) {
			defer workers.Done()
			ctx, cancel := context.WithTimeout(run.ctx, 3*time.Minute)
			defer cancel()
			outcome := customSearchSource(ctx, run.query, config.Pages, source)
			searches.addSource(run.id, outcome, TagJobs(outcome.Jobs, cfg))
		}(source)
	}
	workers.Wait()
	userStoreMu.RLock()
	defer userStoreMu.RUnlock()
	identity, exists := accountIdentityUnsafe(run.owner)
	if !exists || !identity.Equal(run.accountCreatedAt) {
		searches.revokeRun(run.id)
	}
	results, keepHistory := searches.finish(run.id)
	if !keepHistory {
		return
	}
	file := ""
	if len(results) > 0 {
		file = saveSearchResults(run.id, results)
	}
	entry := SearchHistoryEntry{ID: run.id, Timestamp: time.Now(), Type: "custom_search", Query: run.query, ResultCount: len(results), ResultsFile: file}
	if err := addHistoryEntry(run.owner, entry); err != nil {
		log.Printf("Search finished but was not added to history: %v", err)
		deleteSearchResults(file)
	}
}

func searchOwner(w http.ResponseWriter, r *http.Request) string {
	owner := r.Header.Get("X-Auth-User") // Set/overwritten by requireAuth, never taken from JSON or query parameters.
	if owner == "" {
		jsonError(w, "Authentication required", http.StatusUnauthorized)
	}
	return owner
}

func handleCustomSearch(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}
	owner := searchOwner(w, r)
	if owner == "" {
		return
	}
	var request struct {
		Query string `json:"query"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096)).Decode(&request); err != nil {
		jsonError(w, "Invalid request", http.StatusBadRequest)
		return
	}
	request.Query = strings.TrimSpace(request.Query)
	if len(request.Query) < 3 || len(request.Query) > 100 {
		jsonError(w, "Search query must be 3 to 100 characters", http.StatusBadRequest)
		return
	}
	userStoreMu.RLock()
	defer userStoreMu.RUnlock()
	if !requestAccountValidUnsafe(r) {
		jsonError(w, "Account no longer active", http.StatusUnauthorized)
		return
	}
	run, err := searches.start(owner, request.Query)
	if err != nil {
		jsonError(w, err.Error(), http.StatusTooManyRequests)
		return
	}
	run.accountCreatedAt = r.Context().Value(requestAccountKey{}).(User).CreatedAt
	go executeCustomSearch(run)
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(map[string]interface{}{"success": true, "run_id": run.id, "message": "Search started for: " + run.query})
}

func handleCancelSearch(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}
	owner := searchOwner(w, r)
	if owner == "" {
		return
	}
	var request struct {
		RunID string `json:"run_id"`
	}
	if json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096)).Decode(&request) != nil || request.RunID == "" {
		jsonError(w, "A run_id is required", http.StatusBadRequest)
		return
	}
	if !lockRequestAccount(w, r) {
		return
	}
	defer userStoreMu.RUnlock()
	if !searches.cancelRun(owner, request.RunID) {
		jsonError(w, "Search run not found", http.StatusNotFound)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(map[string]interface{}{"success": true, "run_id": request.RunID, "message": "Search cancellation requested; useful results retained"})
}

func handleSearchStatus(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}
	owner := searchOwner(w, r)
	if owner == "" {
		return
	}
	if !lockRequestAccount(w, r) {
		return
	}
	defer userStoreMu.RUnlock()
	response, found := searches.snapshot(owner, r.URL.Query().Get("run_id"))
	if !found {
		jsonError(w, "Search run not found", http.StatusNotFound)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(response)
}
