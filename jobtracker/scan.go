package main

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/fr4nk3nst1ner/salarysleuth/jobtracker/internal/trace"
)

var (
	boardSources = []string{"greenhouse", "lever", "ashby"}
	scanSources  = append([]string{"linkedin"}, boardSources...)
)

type sourceWarning struct {
	Code    string `json:"code"`
	Board   string `json:"board"`
	Company string `json:"company"`
}

type SourceHealth struct {
	Status      string          `json:"status"`
	LastAttempt time.Time       `json:"last_attempt"`
	LastSuccess time.Time       `json:"last_success,omitempty"`
	Warnings    []sourceWarning `json:"warnings,omitempty"`
	Found       int             `json:"found,omitempty"` // By the last scan.
	Usual       int             `json:"usual,omitempty"`
}

type sourceOutcome struct {
	Version  int             `json:"version"`
	Source   string          `json:"source"`
	Status   string          `json:"status"`
	Jobs     []Job           `json:"jobs"`
	Final    bool            `json:"final"`
	Warnings []sourceWarning `json:"warnings,omitempty"`
}

type scanFailure struct{ Outcomes []sourceOutcome }

func (e *scanFailure) Error() string {
	var messages []string
	for _, o := range e.Outcomes {
		if o.Status != "success" {
			messages = append(messages, o.Source+": "+o.Status)
		}
	}
	return "Incomplete scan (saved jobs retained): " + strings.Join(messages, ", ")
}

func outcomeError(outcomes []sourceOutcome) error {
	for _, o := range outcomes {
		if o.Status != "success" {
			return &scanFailure{Outcomes: outcomes}
		}
	}
	return nil
}

// scanScope says how far a scan reaches. It travels in the context.
type scanScope struct {
	international bool
	refresh       bool
	boardsAlso    string   // One more search for company job boards only.
	sources       []string // Only these; nil for all.
	days          int      // LinkedIn jobs posted in the last days; 0 for any time.
	recentDays    int      // Most LinkedIn searches go back only this far; 0 for all of days.
}

type scanScopeKey struct{}

func withScope(ctx context.Context, scope scanScope) context.Context {
	return context.WithValue(ctx, scanScopeKey{}, scope)
}

func scopeOf(ctx context.Context) scanScope {
	scope, _ := ctx.Value(scanScopeKey{}).(scanScope)
	return scope
}

func scanSource(ctx context.Context, query string, pages int, source string) (result sourceOutcome) {
	result = sourceOutcome{Source: source, Status: "failed", Final: true}
	ctx, span := trace.Start(ctx, trace.Internal, "scan "+source)
	defer func() {
		span.Set("scan.status", result.Status)
		span.Set("scan.jobs", len(result.Jobs))
		if result.Status == "failed" {
			span.End("scan failed")
		}
		span.End("")
	}()
	executable := findSalarySleuthExecutable()
	if executable == "" {
		return result
	}
	args := []string{"-nobanner", "-json", "-pages", fmt.Sprint(pages), "-source", source, "-description", query}
	scope := scopeOf(ctx)
	if scope.boardsAlso != "" && source != "linkedin" {
		args[len(args)-1] += "|" + scope.boardsAlso
	}
	if scope.international {
		args = append(args, "-international")
	}
	if scope.refresh {
		args = append(args, "-max-jobs", "20000") // The boards are read once for several lists.
		args = append(args, descriptionArgs()...)
	}
	if scope.days > 0 {
		args = append(args, "-days", fmt.Sprint(scope.days))
	}
	if scope.recentDays > 0 {
		args = append(args, "-recent-days", fmt.Sprint(scope.recentDays))
	}
	command := exec.CommandContext(ctx, executable, args...)
	command.Env = traceEnvironment(ctx)
	command.Stderr = proxyWarnings{}
	output, err := command.StdoutPipe()
	if err != nil || command.Start() != nil {
		return result
	}
	// Keep only the latest event: each one repeats every job so far.
	scanner := bufio.NewScanner(output)
	scanner.Buffer(make([]byte, 4096), 64*1024*1024)
	validFinal, invalid := false, false
	for scanner.Scan() {
		var event sourceOutcome
		var fields struct{ Jobs json.RawMessage }
		if json.Unmarshal(scanner.Bytes(), &fields) != nil || fields.Jobs == nil {
			invalid = true
			continue
		}
		if json.Unmarshal(scanner.Bytes(), &event) != nil || event.Version != 1 || event.Source != source {
			invalid = true
			continue
		}
		switch event.Status {
		case "success", "partial", "failed", "canceled":
		default:
			invalid = true
			continue
		}
		for _, warning := range event.Warnings {
			if (warning.Code != "board_not_found" && warning.Code != "board_removed") || strings.TrimSpace(warning.Board) == "" || strings.TrimSpace(warning.Company) == "" {
				invalid = true
			}
		}
		result = event
		validFinal = event.Final
	}
	if scanner.Err() != nil {
		invalid = true
		command.Process.Kill() // It may be waiting for its output to be read.
	}
	runErr := command.Wait()
	if (runErr != nil && (!validFinal || result.Status == "success")) || !validFinal || invalid {
		result.Status = "failed"
		if len(result.Jobs) > 0 {
			result.Status = "partial"
		}
	}
	if ctx.Err() == context.Canceled {
		result.Status = "canceled"
	}
	result.Source = source
	result.Final = true
	for _, warning := range result.Warnings {
		if warning.Code == "board_removed" {
			log.Printf("Coverage exclusion (%s): board %s no longer scanned; saved jobs for %s retained", source, warning.Board, warning.Company)
		} else {
			log.Printf("Configuration warning (%s): board %s returned 404; saved jobs for %s retained", source, warning.Board, warning.Company)
		}
	}
	now := time.Now()
	for i := range result.Jobs {
		result.Jobs[i].Source = source
		if result.Jobs[i].SalaryRange == noPay {
			result.Jobs[i].SalaryRange = ""
		}
		result.Jobs[i].ID = generateJobID(result.Jobs[i])
		result.Jobs[i].FirstSeen = now
		result.Jobs[i].LastSeen = now
	}
	return result
}

const (
	sourceTimeout  = 6 * time.Minute
	refreshTimeout = 45 * time.Minute // Most of it is waiting after LinkedIn refuses a page.
	refreshDays    = 30
	refreshRecent  = 2 // The scan is daily. Each LinkedIn search goes back refreshDays every fourth day only.
	// LinkedIn never lists everything in one scan, so a job stays this long
	// after it was last seen.
	keepUnseenLinkedIn = 14 * 24 * time.Hour
)

func scanAll(ctx context.Context, query string, pages int) []sourceOutcome {
	sources := scopeOf(ctx).sources
	if sources == nil {
		sources = scanSources
	}
	results := make(chan sourceOutcome, len(sources))
	for _, source := range sources {
		go func(source string) {
			limit := sourceTimeout
			if scopeOf(ctx).refresh {
				limit = refreshTimeout
			}
			sourceCtx, cancel := context.WithTimeout(ctx, limit)
			defer cancel()
			results <- scanSource(sourceCtx, query, pages, source)
		}(source)
	}
	bySource := make(map[string]sourceOutcome)
	for range sources {
		r := <-results
		bySource[r.Source] = r
	}
	var outcomes []sourceOutcome
	for _, source := range sources {
		outcomes = append(outcomes, bySource[source])
	}
	return outcomes
}

// dropRepeats leaves out a LinkedIn copy of a job that a company board lists,
// because the board's own listing is complete. A board job that is no longer
// seen may be closed, so it doesn't count.
func dropRepeats(jobs []TaggedJob) []TaggedJob {
	name := func(job Job) string {
		return strings.ToLower(strings.Join(strings.Fields(job.Company+"|"+job.Title), " "))
	}
	boards := make(map[string]bool)
	firstSeen := make(map[string]time.Time) // Of the LinkedIn copies, so a role isn't new again.
	for _, job := range jobs {
		if job.Job.Source != "linkedin" && !job.Job.International && job.Job.Company != "" && time.Since(job.Job.LastSeen) < 3*24*time.Hour {
			boards[name(job.Job)] = true
		}
		if key := name(job.Job); job.Job.Source == "linkedin" && (firstSeen[key].IsZero() || job.Job.FirstSeen.Before(firstSeen[key])) {
			firstSeen[key] = job.Job.FirstSeen
		}
	}
	kept := make([]TaggedJob, 0, len(jobs))
	for _, job := range jobs {
		if job.Job.Source != "linkedin" || !boards[name(job.Job)] {
			if first := firstSeen[name(job.Job)]; !first.IsZero() && !job.Job.International && first.Before(job.Job.FirstSeen) && job.Job.Source != "linkedin" {
				job.Job.FirstSeen = first
			}
			kept = append(kept, job)
		}
	}
	return kept
}

// alertable picks the new jobs worth a message: those the page shows by default.
func alertable(jobs []Job) []Job {
	tagged := make([]TaggedJob, 0, len(jobs))
	for _, job := range jobs {
		if !job.International {
			tagged = append(tagged, TaggedJob{Job: job})
		}
	}
	var kept []Job
	for _, job := range dropRepeats(tagged) {
		kept = append(kept, job.Job)
	}
	return kept
}

// proxyWarnings logs when the scraper's proxies fail or it can't keep
// descriptions, and drops its other notes.
type proxyWarnings struct{}

func (proxyWarnings) Write(text []byte) (int, error) {
	for _, line := range strings.Split(string(text), "\n") {
		if strings.HasPrefix(line, "Proxy rotation:") || strings.HasPrefix(line, "Descriptions are not kept:") {
			log.Print(line)
		}
	}
	return len(text), nil
}

func outcomeJobs(outcomes []sourceOutcome) []Job {
	var jobs []Job
	for _, o := range outcomes {
		jobs = append(jobs, o.Jobs...)
	}
	return jobs
}

// Only final successful coverage grants permission to retire a source's old jobs.
func mergeSourceResults(before JobStore, outcomes []sourceOutcome) ([]Job, JobStore) {
	observed := outcomeJobs(outcomes)
	newJobs, after := processJobs(observed, before)
	seen := make(map[string]bool)
	for _, j := range observed {
		seen[j.ID] = true
	}
	complete := make(map[string]bool)
	retained := make(map[string][]sourceWarning)
	if after.Sources == nil {
		after.Sources = make(map[string]SourceHealth)
	}
	now := time.Now()
	anySuccess := false
	answered := make(map[string]bool)
	for _, o := range outcomes {
		success := o.Final && o.Status == "success"
		complete[o.Source] = success
		answered[o.Source] = success || len(o.Jobs) > 0
		retained[o.Source] = o.Warnings
		health := after.Sources[o.Source]
		health.Status = o.Status
		health.Warnings = append([]sourceWarning(nil), o.Warnings...)
		health.LastAttempt = now
		health.Usual = usualCount(health.Usual, health.Found)
		health.Found = len(o.Jobs)
		if success {
			health.LastSuccess = now
			anySuccess = true
		}
		after.Sources[o.Source] = health
	}
	kept := make([]Job, 0, len(after.Jobs))
	for _, j := range after.Jobs {
		if j.Source == "linkedin" {
			// One failed page makes a scan partial, so go by age instead.
			old := now.Sub(j.LastSeen) >= keepUnseenLinkedIn
			if seen[j.ID] || !old || !answered[j.Source] || (j.LastSeen.IsZero() && !complete[j.Source]) {
				kept = append(kept, j)
			}
			continue
		}
		if !complete[j.Source] || seen[j.ID] || retainedForMissingBoard(j, retained[j.Source]) {
			kept = append(kept, j)
		}
	}
	after.Jobs = kept
	after.LastUpdated = before.LastUpdated
	if anySuccess {
		after.LastUpdated = now
	}
	return newJobs, after
}

func retainedForMissingBoard(job Job, warnings []sourceWarning) bool {
	company := strings.ToLower(strings.Join(strings.Fields(job.Company), " "))
	for _, warning := range warnings {
		// Existing scraper snapshots use these same display names. Legacy jobs
		// with no company identity cannot safely be assigned to a covered board.
		if company == "" || company == strings.ToLower(strings.Join(strings.Fields(warning.Company), " ")) {
			return true
		}
	}
	return false
}

func mergeSourceWarnings(previous, current []sourceWarning) []sourceWarning {
	var merged []sourceWarning
	seen := make(map[string]bool)
	for _, warnings := range [][]sourceWarning{previous, current} {
		for _, warning := range warnings {
			key := warning.Code + ":" + warning.Board
			if !seen[key] {
				merged = append(merged, warning)
				seen[key] = true
			}
		}
	}
	return merged
}

func refreshJobs(ctx context.Context) ([]Job, JobStore, error) {
	ctx, span := trace.Start(ctx, trace.Internal, "refresh jobs")
	defer span.End("")
	// The list holds international jobs too; the page hides them until asked.
	newJobs, store, err := refreshWith(withScope(ctx, scanScope{international: true, refresh: true, days: refreshDays, recentDays: refreshRecent, boardsAlso: "security"}), scanAll, 1, 0)
	newJobs, store = addPostedPay(ctx, store, newJobs)
	span.Set("jobs.new", len(newJobs))
	span.Set("jobs.saved", len(store.Jobs))
	return newJobs, store, err
}

func refreshWith(ctx context.Context, scan func(context.Context, string, int) []sourceOutcome, passes int, pause time.Duration) ([]Job, JobStore, error) {
	aggregate := make(map[string]sourceOutcome)
	jobsBySource := make(map[string]map[string]Job)
	for pass := 0; pass < passes; pass++ {
		for _, r := range scan(ctx, config.Description, config.Pages) {
			previous, exists := aggregate[r.Source]
			r.Warnings = mergeSourceWarnings(previous.Warnings, r.Warnings)
			// A failed/partial pass cannot be hidden by a later successful pass.
			if exists && previous.Status != "success" {
				r.Status = previous.Status
			}
			if jobsBySource[r.Source] == nil {
				jobsBySource[r.Source] = make(map[string]Job)
			}
			for _, j := range r.Jobs {
				jobsBySource[r.Source][j.ID] = j
			}
			r.Jobs = nil
			aggregate[r.Source] = r
		}
		if ctx.Err() != nil {
			break
		}
		if pass+1 < passes {
			select {
			case <-ctx.Done():
			case <-time.After(pause):
			}
		}
	}
	var outcomes []sourceOutcome
	var observed []Job
	for _, source := range scanSources {
		r, exists := aggregate[source]
		if !exists {
			r = sourceOutcome{Source: source, Status: "failed", Final: true}
		}
		if ctx.Err() == context.Canceled {
			r.Status = "canceled"
		}
		for _, j := range jobsBySource[source] {
			r.Jobs = append(r.Jobs, j)
		}
		observed = append(observed, r.Jobs...)
		r.Jobs = filterSecurityJobs(r.Jobs)
		outcomes = append(outcomes, r)
	}
	var newJobs []Job
	var before, after JobStore
	stored := storageSpan(ctx, "save scan")
	err := withJobsLocked(func() (err error) {
		if before, err = readJobStore(); err != nil {
			return err
		}
		newJobs, after = mergeSourceResults(before, outcomes)
		recordJobEvents(mainList, observed, outcomes, before.Jobs, after.Jobs, time.Now())
		return saveJobStore(after)
	})
	stored()
	if err != nil {
		return nil, before, err
	}
	return newJobs, after, outcomeError(outcomes)
}

func readJobStore() (JobStore, error) {
	data, err := os.ReadFile(filepath.Join(config.DataDir, "jobs.json"))
	if os.IsNotExist(err) {
		return JobStore{Jobs: []Job{}}, nil
	}
	if err != nil {
		return JobStore{}, fmt.Errorf("cannot read saved jobs: %w", err)
	}
	var fields map[string]json.RawMessage
	if json.Unmarshal(data, &fields) != nil || fields["jobs"] == nil {
		return JobStore{}, fmt.Errorf("saved jobs are invalid; restore jobs.json before refreshing")
	}
	var store JobStore
	if err := json.Unmarshal(data, &store); err != nil {
		return JobStore{}, fmt.Errorf("saved jobs are invalid; restore jobs.json before refreshing")
	}
	return store, nil
}

func sourceSummary(store JobStore) string {
	if len(store.Sources) == 0 {
		return "Source health unknown (older snapshot); saved jobs retained until successful coverage."
	}
	var sources []string
	for name := range store.Sources {
		sources = append(sources, name)
	}
	sort.Strings(sources)
	var messages []string
	for _, name := range sources {
		h := store.Sources[name]
		message := name + ": " + h.Status
		if h.Status != "success" {
			message += " — stale; saved jobs retained"
		}
		if !h.LastSuccess.IsZero() {
			message += "; last success " + h.LastSuccess.Format(time.RFC3339)
		}
		if len(h.Warnings) > 0 {
			var boards, removed []string
			for _, warning := range h.Warnings {
				if warning.Code == "board_removed" {
					removed = append(removed, warning.Board)
				} else {
					boards = append(boards, warning.Board)
				}
			}
			if len(boards) > 0 {
				message += "; configuration warning: missing boards " + strings.Join(boards, ", ")
			}
			if len(removed) > 0 {
				message += "; no longer tracked: " + strings.Join(removed, ", ")
			}
			message += "; their saved jobs retained"
		}
		messages = append(messages, message)
	}
	return strings.Join(messages, " | ")
}

// Aggregate coverage without confusing a healthy empty search with missing data.
func scanStatus(health map[string]SourceHealth, jobs int) string {
	if len(health) == 0 {
		return "unknown"
	}
	succeeded, canceled, partial := 0, 0, false
	for _, state := range health {
		if state.Status == "success" {
			succeeded++
		}
		if state.Status == "canceled" {
			canceled++
		}
		if state.Status == "partial" {
			partial = true
		}
	}
	if succeeded == len(health) {
		return "success"
	}
	if canceled == len(health) {
		return "canceled"
	}
	if succeeded > 0 || partial || jobs > 0 {
		return "partial"
	}
	return "failed"
}

func writeJobStore(store JobStore) error {
	data, err := json.MarshalIndent(store, "", "  ")
	if err != nil {
		return err
	}
	temporary, err := os.CreateTemp(config.DataDir, ".jobs-*.json")
	if err != nil {
		return err
	}
	defer os.Remove(temporary.Name())
	if _, err = temporary.Write(data); err != nil {
		temporary.Close()
		return err
	}
	if err = temporary.Sync(); err != nil {
		temporary.Close()
		return err
	}
	if err = temporary.Close(); err != nil {
		return err
	}
	if err = os.Chmod(temporary.Name(), 0644); err != nil {
		return err
	}
	return os.Rename(temporary.Name(), filepath.Join(config.DataDir, "jobs.json"))
}
