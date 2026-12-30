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
	"unicode"

	"github.com/fr4nk3nst1ner/salarysleuth/jobtracker/internal/trace"
)

const (
	maxSearchWorkers     = 4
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
	guest, public              bool // public: a guest or a self-registered account
	limited, international     bool
	readingPay                 bool
	pages                      int
	cached                     []sourceOutcome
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
			// Forget searches by the public before those by invited accounts.
			if !run.running && (oldest == nil || (run.public && !oldest.public) ||
				(run.public == oldest.public && run.finished.Before(oldest.finished))) {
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
	return s.startAs(User{Username: owner}, query, config.Pages, nil)
}

// startAs admits a search. One answered from recent results needs no worker.
func (s *searchRegistry) startAs(user User, query string, pages int, cached []sourceOutcome) (*searchRun, error) {
	return s.startWithin(user, query, pages, false, cached)
}

func (s *searchRegistry) startWithin(user User, query string, pages int, international bool, cached []sourceOutcome) (*searchRun, error) {
	owner := user.Username
	s.mu.Lock()
	defer s.mu.Unlock()
	s.prune(time.Now())
	active, own, public := 0, 0, 0
	for _, run := range s.runs {
		if run.running && run.cached == nil {
			active++
			if run.public {
				public++
			}
			if run.owner == owner {
				own++
			}
		}
	}
	if cached == nil && (active >= maxSearchWorkers || own >= maxUserSearchWorkers || (user.public() && public >= maxPublicSearchWorkers)) {
		return nil, fmt.Errorf("Other searches are running. Try again in a minute.")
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
	run := &searchRun{id: id, owner: owner, query: query, done: make(chan struct{}), ctx: ctx, cancel: cancel, started: time.Now(), running: true, sources: make(map[string]SourceHealth),
		guest: user.Role == guestRole, public: user.public(), pages: pages, international: international, cached: cached, accountCreatedAt: user.CreatedAt}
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
	if run.public && len(jobs) > maxPublicJobsPerSource {
		jobs, run.limited = jobs[:maxPublicJobsPerSource], true
	}
	run.results = append(run.results, jobs...)
}

// unpaid leaves out jobs that show pay, to spare LinkedIn during a search.
func unpaid(jobs []Job) []Job {
	var waiting []Job
	for _, job := range jobs {
		if needsPay(job) {
			waiting = append(waiting, job)
		}
	}
	return waiting
}

// setPay adds posted pay to a job already shown.
func (s *searchRegistry) setPay(id, link string, read posting) {
	s.mu.Lock()
	defer s.mu.Unlock()
	run := s.runs[id]
	if run == nil {
		return
	}
	for i := range run.results {
		if job := &run.results[i].Job; job.URL == link && needsReading(*job) {
			read.add(job)
			hideDescription(job)
			run.results[i].readFacts()
		}
	}
}

func (s *searchRegistry) setReadingPay(id string, reading bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if run := s.runs[id]; run != nil {
		run.readingPay = reading
	}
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
	results := dropRepeats(run.results)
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
		"run_id": run.id, "status": status, "is_searching": run.running, "query": run.query, "international": run.international,
		"results": results, "count": len(results), "sources": health, "source_summary": sourceSummary(JobStore{Sources: health}),
	}
	if run.running {
		response["message"] = fmt.Sprintf("Searching for: %s... Found %d jobs so far, waiting for more sources...", run.query, len(results))
		if run.readingPay && len(run.sources) == len(scanSources) {
			response["message"] = fmt.Sprintf("Found %d jobs for %s. Checking job pages for posted pay...", len(results), run.query)
		}
	}
	if run.limited {
		response["limited"] = maxPublicJobsPerSource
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
	outcomes := make([]sourceOutcome, len(scanSources))
	if run.cached != nil {
		for _, outcome := range run.cached {
			// Pages read since then may have added pay.
			outcome.Jobs = append([]Job(nil), outcome.Jobs...)
			addKnownPay(outcome.Jobs)
			searches.addSource(run.id, outcome, TagJobs(outcome.Jobs, cfg))
		}
	}
	searchCtx, span := trace.Start(run.ctx, trace.Internal, "job search")
	span.Set("search.cached", run.cached != nil)
	span.Set("search.international", run.international)
	defer span.End("")
	for i, source := range scanSources {
		if run.cached != nil {
			break
		}
		workers.Add(1)
		go func(i int, source string) {
			defer workers.Done()
			ctx, cancel := context.WithTimeout(withScope(searchCtx, scanScope{international: run.international}), 3*time.Minute)
			defer cancel()
			outcome := customSearchSource(ctx, run.query, run.pages, source)
			if run.public && len(outcome.Jobs) > maxPublicJobsPerSource+1 {
				outcome.Jobs = outcome.Jobs[:maxPublicJobsPerSource+1] // One more shows there were more.
			}
			searches.addSource(run.id, outcome, TagJobs(outcome.Jobs, cfg))
			if source == "linkedin" {
				searches.setReadingPay(run.id, true)
				read := make(map[string]posting)
				findPostedPay(searchCtx, unpaid(outcome.Jobs), searchPayBudget, func() bool { return payReadAllowed(run.public) }, func(link string, pay posting) {
					read[link] = pay
					searches.setPay(run.id, link, pay)
				})
				setPostedPay(outcome.Jobs, read)
				searches.setReadingPay(run.id, false)
			}
			outcomes[i] = outcome
		}(i, source)
	}
	workers.Wait()
	span.End("")
	if run.public && run.cached == nil && run.ctx.Err() == nil {
		recentSearches.put(cacheName(run.query, run.international), outcomes, time.Now())
	}
	if run.guest { // No account to check, and no history to keep.
		searches.finish(run.id)
		return
	}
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
	results = dropRepeats(results)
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
		Query         string `json:"query"`
		International bool   `json:"international"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096)).Decode(&request); err != nil {
		jsonError(w, "Invalid request", http.StatusBadRequest)
		return
	}
	// "|" separates searches for the scraper; one request is one search.
	request.Query = strings.TrimSpace(strings.ReplaceAll(request.Query, "|", " "))
	if letters := strings.Map(func(r rune) rune {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			return r
		}
		return -1
	}, request.Query); len([]rune(letters)) < 3 || len(request.Query) > 100 {
		jsonError(w, "Search query must be 3 to 100 characters", http.StatusBadRequest)
		return
	}
	if !lockRequestAccount(w, r) {
		return
	}
	defer userStoreMu.RUnlock()
	user, pages := requestUser(r), config.Pages
	if user.public() && pages > publicSearchPages {
		pages = publicSearchPages
	}
	// Invited accounts always get a fresh search, and theirs aren't shared.
	var cached []sourceOutcome
	undo := func() {}
	if user.public() {
		cached = recentSearches.get(cacheName(request.Query, request.International), time.Now())
		rules := newSearchRules(user, clientAddress(r))
		if cached != nil {
			rules = repeatSearchRules(clientAddress(r))
		}
		var wait time.Duration
		var blocked string
		if undo, wait, blocked = publicUsage.take(time.Now(), rules); wait > 0 {
			message := fmt.Sprintf("You've reached the search limit. Try again in %s.", waitText(wait))
			if strings.HasPrefix(blocked, "all:") {
				message = publicSearchBusyReply
			} else if user.Role == guestRole && cached == nil && openSignupEnabled() {
				message += " A free account gets more searches."
			}
			w.Header().Set("Retry-After", fmt.Sprint(int(wait/time.Second)+1))
			jsonError(w, message, http.StatusTooManyRequests)
			return
		}
	}
	run, err := searches.startWithin(user, request.Query, pages, request.International, cached)
	if err != nil {
		undo()
		jsonError(w, err.Error(), http.StatusTooManyRequests)
		return
	}
	go executeCustomSearch(run)
	countUse(r, user, countSearches, "")
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(map[string]interface{}{"success": true, "run_id": run.id, "cached": cached != nil, "message": "Search started for: " + run.query})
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
	if user := requestUser(r); user.public() {
		if _, wait, _ := publicUsage.take(time.Now(), addressRules("poll", clientAddress(r), 240, time.Minute)); wait > 0 {
			w.Header().Set("Retry-After", "60")
			jsonError(w, "Too many requests. Try again in a minute.", http.StatusTooManyRequests)
			return
		}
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
