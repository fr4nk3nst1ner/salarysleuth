package main

import (
	"context"
	"crypto/sha256"
	"flag"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/fr4nk3nst1ner/salarysleuth/jobtracker/internal/trace"
)

// stripANSI removes ANSI escape codes from a string
func stripANSI(str string) string {
	ansiRegex := regexp.MustCompile(`\x1b\[[0-9;]*m`)
	return ansiRegex.ReplaceAllString(str, "")
}

// isValidSalary checks if a salary string is within reasonable bounds
// Rejects salaries over $5 million as they are likely parsing errors
func isValidSalary(salary string) bool {
	if salary == "" {
		return false
	}
	// Extract numeric value from salary string
	re := regexp.MustCompile(`\$([0-9,]+)`)
	match := re.FindStringSubmatch(salary)
	if match == nil {
		return true // Can't parse, assume valid
	}
	numStr := strings.ReplaceAll(match[1], ",", "")
	num, err := strconv.ParseInt(numStr, 10, 64)
	if err != nil {
		return true // Can't parse, assume valid
	}
	// Reject if salary is over $5 million (clearly an error)
	return num <= 5000000
}

// defaultDescription finds security jobs, offensive ones above all. Horizon3.ai
// and SailPoint are named because LinkedIn ranks their jobs too low to reach.
const defaultDescription = `"offensive security"|"red team"|"attack engineer"|"penetration tester"|Horizon3.ai attack engineer|SailPoint red team|"security engineer"|cybersecurity`

const noPay = "Not Available" // What the scraper says when no pay is posted.

// Job represents a curated job listing
type Job struct {
	ID          string `json:"id"`
	Company     string `json:"company"`
	Title       string `json:"title"`
	Location    string `json:"location"`
	URL         string `json:"url"`
	SalaryRange string `json:"salary_range,omitempty"`
	// PayChecked is set once the job's own page was read for posted pay.
	// The name changes when more kinds of pay are read, so pages are read again.
	PayChecked bool `json:"pay_checked_2,omitempty"`
	// Details is what the description asks for. DetailsChecked is set once a
	// LinkedIn job's own page was read for it. Change the stored name when the
	// rules in internal/utils/details.go change, to have the pages read again.
	Details        *JobDetails `json:"details,omitempty"`
	DetailsChecked bool        `json:"details_checked_4,omitempty"`
	// International is set for jobs that are only outside the United States.
	International bool      `json:"international,omitempty"`
	Source        string    `json:"source"`
	Posted        string    `json:"posted,omitempty"` // The day the source says it was posted; FirstSeen is ours.
	FirstSeen     time.Time `json:"first_seen"`
	LastSeen      time.Time `json:"last_seen"`
}

// JobDetails is what a description asks for, as the scraper reads it. Empty
// means it doesn't say.
type JobDetails struct {
	Years     int      `json:"years,omitempty"`     // Of experience, at least.
	Clearance string   `json:"clearance,omitempty"` // "active", "obtain" (must be able to get one) or "helpful"
	Citizen   string   `json:"citizen,omitempty"`   // "citizen", "person" if permanent residents qualify too, or "export" if others can with an export authorization
	Visa      string   `json:"visa,omitempty"`      // "yes" if it sponsors, "no" if it doesn't
	Needs     []string `json:"needs,omitempty"`     // The first few requirements, shortened.
	Skills    []string `json:"skills,omitempty"`    // Named in the description, required ones first.
	Text      string   `json:"text,omitempty"`      // Which kept description it is, if they are kept.
}

// JobStore represents the stored job data
type JobStore struct {
	LastUpdated time.Time               `json:"last_updated"`
	Jobs        []Job                   `json:"jobs"`
	Sources     map[string]SourceHealth `json:"sources,omitempty"`
}

// Config holds application configuration
type Config struct {
	TelegramBotToken string
	TelegramChatID   string
	DataDir          string
	WebPort          int
	RunScraper       bool
	Pages            int
	Description      string
}

var config Config

func main() {
	// Parse command line flags
	runScraper := flag.Bool("scrape", false, "Run the scraper to fetch new jobs")
	webOnly := flag.Bool("web", false, "Run only the web server")
	webPort := flag.Int("port", 8080, "Web server port")
	pages := flag.Int("pages", 20, "Number of pages to scrape")
	description := flag.String("description", defaultDescription, "Job to search for; separate several with |, and quote exact phrases")
	backupTo := flag.String("backup", "", "Write a checked backup of the data directory into this folder")
	checkFile := flag.String("check-backup", "", "Check a backup file without changing anything")
	restoreFile := flag.String("restore", "", "Replace the data directory with this backup (stop the tracker first)")
	listsOnly := flag.Bool("lists", false, "Update only the ready-made lists, such as software engineering")
	flag.Parse()

	// Determine data directory
	dataDir := os.Getenv("DATA_DIR")
	if dataDir == "" {
		// Get the directory where this executable is located
		execPath, err := os.Executable()
		if err != nil {
			execPath, _ = os.Getwd()
		}
		baseDir := filepath.Dir(execPath)

		// If running with go run, use current working directory
		if strings.Contains(execPath, "go-build") {
			baseDir, _ = os.Getwd()
		}
		dataDir = filepath.Join(baseDir, "data")
	}

	config = Config{
		TelegramBotToken: os.Getenv("TELEGRAM_BOT_TOKEN"),
		TelegramChatID:   os.Getenv("TELEGRAM_CHAT_ID"),
		DataDir:          dataDir,
		WebPort:          *webPort,
		RunScraper:       *runScraper,
		Pages:            *pages,
		Description:      *description,
	}
	if strings.TrimSpace(config.Description) == "" {
		config.Description = defaultDescription
	}

	if *backupTo != "" || *checkFile != "" || *restoreFile != "" {
		if err := runBackupCommand(*backupTo, *checkFile, *restoreFile); err != nil {
			fmt.Fprintln(os.Stderr, "Error:", err)
			os.Exit(1)
		}
		return
	}

	// Ensure data directory exists
	if err := os.MkdirAll(config.DataDir, 0755); err != nil {
		log.Fatalf("Failed to create data directory: %v", err)
	}
	if *webOnly || *runScraper || *listsOnly {
		if err := restoreInterrupted(); err != nil {
			log.Fatal(err)
		}
	}

	if *webOnly {
		// Run only the web server
		log.Printf("Starting web server on port %d...\n", config.WebPort)
		startWebServer()
		return
	}

	if *listsOnly {
		err := refreshReadyLists(context.Background(), scanAll)
		pruneDescriptions(time.Now())
		trace.Flush()
		if err != nil {
			log.Fatal(err)
		}
		return
	}

	if *runScraper {
		newJobs, store, err := refreshJobs(context.Background())
		trace.Flush()
		log.Print(sourceSummary(store))
		if len(newJobs) > 0 {
			ensureAlertsDir()
			notifySubscribedUsers("Default OffSec Scan", newJobs)
		}
		// A tracker set up for its own searches doesn't get these lists.
		if config.Description == defaultDescription {
			// Their problems don't make the scan a failed one.
			if err := refreshReadyLists(context.Background(), scanAll); err != nil {
				log.Print(err)
			}
			trace.Flush()
		}
		pruneDescriptions(time.Now())
		if err != nil {
			log.Print(err)
			os.Exit(1)
		}
		log.Printf("Job tracking complete. %d jobs in store.", len(store.Jobs))
	}

	// Start web server if requested or by default after scraping
	if !*runScraper && !*webOnly {
		fmt.Println("Usage:")
		fmt.Println("  -scrape    Run the scraper to fetch and process new jobs")
		fmt.Println("  -lists     Update only the ready-made lists, such as software engineering")
		fmt.Println("  -web       Run only the web server")
		fmt.Println("  -port N    Web server port (default: 8080)")
		fmt.Println("  -pages N   Number of pages to scrape (default: 20)")
		fmt.Println("  -description \"text\"  Job description to search for")
		fmt.Println("  -backup DIR         Write a checked backup of your data into DIR")
		fmt.Println("  -check-backup FILE  Check a backup without changing anything")
		fmt.Println("  -restore FILE       Replace your data with a backup (stop the tracker first)")
		fmt.Println("\nExamples:")
		fmt.Println("  go run . -scrape              # Run scraper and send notifications")
		fmt.Println("  go run . -web                 # Start web server only")
		fmt.Println("  go run . -scrape -web         # Scrape then start web server")
	}

	if *runScraper && *webOnly {
		log.Printf("Starting web server on port %d...\n", config.WebPort)
		startWebServer()
	}
}

func getEnvOrDefault(key, defaultVal string) string {
	if val := os.Getenv(key); val != "" {
		return val
	}
	return defaultVal
}

// runSalarySleuth executes the salarysleuth command and parses the output
func runSalarySleuth(description string, pages int) ([]Job, error) {
	return runSalarySleuthWithContext(context.Background(), description, pages)
}

// runSalarySleuthWithContext runs each source in parallel with per-source timeouts.
// LinkedIn is fast (pages-based), Greenhouse/Lever iterate company lists and are slower.
func runSalarySleuthWithContext(ctx context.Context, description string, pages int) ([]Job, error) {
	outcomes := scanAll(ctx, description, pages)
	return outcomeJobs(outcomes), outcomeError(outcomes)
}

func runSingleSourceSearch(ctx context.Context, description string, pages int, source string) ([]Job, error) {
	outcome := scanSource(ctx, description, pages, source)
	return outcome.Jobs, outcomeError([]sourceOutcome{outcome})
}

func findSalarySleuthExecutable() string {
	// Check for environment variable first (set by run-scraper.sh)
	if binPath := os.Getenv("SALARYSLEUTH_BIN"); binPath != "" && fileExists(binPath) {
		return binPath
	}

	// Check for Docker environment
	if _, err := os.Stat("/app/salarysleuth"); err == nil {
		return "/app/salarysleuth"
	}

	// Check in same directory as jobtracker
	execPath, err := os.Executable()
	if err == nil {
		execDir := filepath.Dir(execPath)
		if path := filepath.Join(execDir, "salarysleuth"); fileExists(path) {
			return path
		}
		// Check parent directory
		if path := filepath.Join(filepath.Dir(execDir), "salarysleuth"); fileExists(path) {
			return path
		}
	}

	// Try project root
	projectRoot := findProjectRoot()
	if path := filepath.Join(projectRoot, "salarysleuth"); fileExists(path) {
		return path
	}

	// Fall back to error - don't use "go" as it causes issues
	log.Print("Could not find salarysleuth executable; rebuild both CLI and tracker before scanning")
	return ""
}

func fileExists(path string) bool {
	_, err := os.Stat(path)
	return err == nil
}

func findProjectRoot() string {
	// Check for Docker environment variable first
	if root := os.Getenv("SALARYSLEUTH_ROOT"); root != "" {
		return root
	}

	// Check common Docker paths
	dockerPaths := []string{
		"/app/salarysleuth",
		"/app",
	}
	for _, p := range dockerPaths {
		if _, err := os.Stat(filepath.Join(p, "cmd", "salarysleuth", "main.go")); err == nil {
			return p
		}
	}

	// Try to find project root by looking for the cmd/salarysleuth directory
	dir, _ := os.Getwd()

	// First check if we're in the jobtracker subdirectory
	if filepath.Base(dir) == "jobtracker" {
		parent := filepath.Dir(dir)
		if _, err := os.Stat(filepath.Join(parent, "cmd", "salarysleuth", "main.go")); err == nil {
			return parent
		}
	}

	// Check current directory
	if _, err := os.Stat(filepath.Join(dir, "cmd", "salarysleuth", "main.go")); err == nil {
		return dir
	}

	// Walk up looking for the main project
	for {
		if _, err := os.Stat(filepath.Join(dir, "cmd", "salarysleuth", "main.go")); err == nil {
			return dir
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			break
		}
		dir = parent
	}

	// Default to parent of current directory
	cwd, _ := os.Getwd()
	return filepath.Dir(cwd)
}

// parseScraperOutput parses the text output from salarysleuth
func parseScraperOutput(output string) ([]Job, error) {
	var jobs []Job
	lines := strings.Split(output, "\n")

	var currentJob Job
	inJob := false

	for _, line := range lines {
		line = strings.TrimSpace(line)

		if strings.HasPrefix(line, "Company: ") {
			if inJob && currentJob.Company != "" {
				currentJob.ID = generateJobID(currentJob)
				currentJob.FirstSeen = time.Now()
				currentJob.LastSeen = time.Now()
				jobs = append(jobs, currentJob)
			}
			currentJob = Job{}
			currentJob.Company = strings.TrimPrefix(line, "Company: ")
			inJob = true
		} else if strings.HasPrefix(line, "Title: ") {
			currentJob.Title = strings.TrimPrefix(line, "Title: ")
		} else if strings.HasPrefix(line, "Location: ") {
			currentJob.Location = strings.TrimPrefix(line, "Location: ")
		} else if strings.HasPrefix(line, "URL: ") {
			currentJob.URL = strings.TrimPrefix(line, "URL: ")
		} else if strings.HasPrefix(line, "Source: ") {
			currentJob.Source = strings.TrimPrefix(line, "Source: ")
		} else if strings.HasPrefix(line, "Salary Range: ") {
			salary := strings.TrimPrefix(line, "Salary Range: ")
			salary = stripANSI(salary) // Remove ANSI color codes
			if salary != "" && salary != "Not Available" && isValidSalary(salary) {
				currentJob.SalaryRange = salary
			}
		}
	}

	// Don't forget the last job
	if inJob && currentJob.Company != "" {
		currentJob.ID = generateJobID(currentJob)
		currentJob.FirstSeen = time.Now()
		currentJob.LastSeen = time.Now()
		jobs = append(jobs, currentJob)
	}

	return jobs, nil
}

func generateJobID(job Job) string {
	// Create a unique ID from company + title + URL
	if link := postingLink(job); strings.HasPrefix(link, "linkedin-") {
		return link
	}
	base := strings.ToLower(job.Company + "|" + job.Title + "|" + job.URL)
	base = regexp.MustCompile(`[^a-z0-9]+`).ReplaceAllString(base, "-")
	if len(base) > 100 {
		// The end of the link often holds the part that tells two jobs apart.
		base = fmt.Sprintf("%s-%x", base[:87], sha256.Sum256([]byte(job.URL)))[:100]
	}
	return base
}

// filterSecurityJobs keeps the jobs that belong in the main list, by the rules
// in config.yaml.
func filterSecurityJobs(jobs []Job) []Job {
	cfg, err := LoadConfig()
	if err != nil {
		log.Printf("Warning: Could not load config, using defaults: %v", err)
		cfg = getDefaultConfig()
	}
	var filtered []Job
	for _, job := range jobs {
		tags := TagJob(job, cfg).Tags
		if !tags.IsExcluded && (len(tags.Categories) > 0 || titleHas(strings.ToLower(job.Title), []string{"security", "cyber"})) {
			filtered = append(filtered, job)
		}
	}
	return filtered
}

var linkedInPosting = regexp.MustCompile(`linkedin\.com/jobs/view/(?:[^/?#]*-)?(\d{6,})/?(?:[?#]|$)`)

// postingLink identifies a posting. LinkedIn's title and tracking text can
// change in a link, but its number doesn't.
func postingLink(job Job) string {
	if match := linkedInPosting.FindStringSubmatch(job.URL); match != nil {
		return "linkedin-" + match[1]
	}
	if job.Source == "linkedin" {
		return strings.SplitN(job.URL, "?", 2)[0]
	}
	return job.URL
}

// processJobs compares new jobs with existing ones, returns new jobs and updated store
func processJobs(newJobs []Job, existingStore JobStore) ([]Job, JobStore) {
	now := time.Now()

	// Create a map of existing jobs by ID
	existingMap := make(map[string]*Job)
	existingLinks, newLinks := make(map[string]*Job), make(map[string]bool)
	for i := range existingStore.Jobs {
		existingMap[existingStore.Jobs[i].ID] = &existingStore.Jobs[i]
		if link := postingLink(existingStore.Jobs[i]); link != "" {
			existingLinks[link] = &existingStore.Jobs[i]
		}
	}

	// Create a map of new jobs by ID
	newMap := make(map[string]bool)
	for i := range newJobs {
		// Older versions made IDs differently. Keep the one a job already has.
		if link := postingLink(newJobs[i]); link != "" {
			if existing := existingLinks[link]; existing != nil && existingMap[newJobs[i].ID] == nil {
				newJobs[i].ID = existing.ID
			}
			newLinks[link] = true
		}
		newMap[newJobs[i].ID] = true
	}

	var actuallyNewJobs []Job
	var updatedJobs []Job

	// Process new jobs
	for _, job := range newJobs {
		if existing, found := existingMap[job.ID]; found {
			// Job exists, update last seen
			existing.LastSeen = now

			// Update salary data if the new scrape has it and existing doesn't
			// This ensures salary data is captured even if it wasn't available initially
			if existing.SalaryRange == noPay { // Saved by older versions.
				existing.SalaryRange = ""
			}
			if job.SalaryRange != "" {
				existing.SalaryRange = job.SalaryRange
			}
			if job.Details != nil {
				existing.Details = job.Details
			}
			if job.Posted != "" {
				existing.Posted = job.Posted
			}
			existing.International, existing.URL = job.International, job.URL
			existing.Title, existing.Location = job.Title, job.Location

			updatedJobs = append(updatedJobs, *existing)
		} else {
			// Truly new job
			job.FirstSeen = now
			job.LastSeen = now
			updatedJobs = append(updatedJobs, job)
			actuallyNewJobs = append(actuallyNewJobs, job)
		}
	}

	// Unqualified observations never authorize removal. Source coverage is applied by mergeSourceResults.
	for _, existing := range existingStore.Jobs {
		if !newMap[existing.ID] && !newLinks[postingLink(existing)] {
			updatedJobs = append(updatedJobs, existing)
		}
	}

	return actuallyNewJobs, JobStore{
		LastUpdated: now,
		Jobs:        updatedJobs,
		Sources:     existingStore.Sources,
	}
}

func loadJobStore() JobStore {
	store, err := readJobStore()
	if err != nil {
		log.Print(err)
		return JobStore{Jobs: []Job{}}
	}
	return store
}

func saveJobStore(store JobStore) error { return writeJobStore(store) }
