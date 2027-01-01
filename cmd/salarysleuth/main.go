package main

import (
	"flag"
	"fmt"
	"log"
	"os"
	"os/signal"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"syscall"

	"github.com/fr4nk3nst1ner/salarysleuth/internal/models"
	"github.com/fr4nk3nst1ner/salarysleuth/internal/trace"
	"github.com/fr4nk3nst1ner/salarysleuth/internal/ui"
	"github.com/fr4nk3nst1ner/salarysleuth/internal/utils"
)

// printExamples displays usage examples for the program
func printExamples() {
	fmt.Println("\n📋 SalarySleuth Usage Examples 📋")
	fmt.Println("\n1. Search for remote jobs across the United States that mention \"OSCP\" in the job description:")
	fmt.Println("   salarysleuth -description \"OSCP\" -remote")

	fmt.Println("\n2. Search only for internships that include \"Software Engineer\" in the title:")
	fmt.Println("   salarysleuth -description \"Software Engineer\" -internships")

	fmt.Println("\n3. Search for jobs in \"San Francisco, CA\" that mention \"Metasploit\" in the job title, and silence the banner:")
	fmt.Println("   salarysleuth -description \"Metasploit\" -city \"San Francisco, CA\" -source linkedin -silence")

	fmt.Println("\n4. Search for jobs at top paying tech companies that mention \"Python\":")
	fmt.Println("   salarysleuth -description \"Python\" -top-pay")

	fmt.Println("\n5. Display the list of top paying companies:")
	fmt.Println("   salarysleuth -top-paying-companies")

	fmt.Println("\n6. Search for \"Software Engineer\" jobs across multiple pages with a proxy:")
	fmt.Println("   salarysleuth -description \"Software Engineer\" -pages 3 -proxy http://localhost:8080")

	fmt.Println("\n7. Search for jobs on Indeed and display results in table format:")
	fmt.Println("   salarysleuth -description \"DevOps\" -source indeed -table")

	fmt.Println("\n8. Search for jobs and display URLs as clickable hyperlinks (requires terminal support):")
	fmt.Println("   salarysleuth -description \"Security Engineer\" -hyperlink")

	fmt.Println("\nFor more information, visit: https://github.com/fr4nk3nst1ner/salarysleuth")
	os.Exit(0)
}

func main() {
	machine := flag.Bool("json", false, "Stream versioned per-source JSON outcomes and cumulative jobs")
	// Command line flags
	description := flag.String("description", "", "Job to search for; separate several with |, and quote exact phrases")
	city := flag.String("city", "", "City to search in")
	titleKeyword := flag.String("title", "", "Title keyword to filter by")
	pages := flag.Int("pages", 10, "Number of pages to scrape")
	source := flag.String("source", "", "Source to scrape (linkedin, greenhouse, lever, ashby, monster, indeed). If not specified, searches all sources.")
	remoteOnly := flag.Bool("remote", false, "Only show remote positions")
	international := flag.Bool("international", false, "Include jobs outside the United States")
	maxJobs := flag.Int("max-jobs", defaultMaxJobs, "Most jobs to take from one source; more makes the search incomplete")
	days := flag.Int("days", 0, "Only LinkedIn jobs posted in the last days (0 for any time)")
	recentDays := flag.Int("recent-days", 0, "Search LinkedIn for jobs this recent, and for -days only with a quarter of the terms, in turn by day")
	postedPay := flag.Bool("posted-pay", false, "Read LinkedIn job links from stdin and stream the pay each one posts as JSON")
	flag.StringVar(&utils.DescriptionFolder, "descriptions", "", "Folder to keep the text of each job description in")
	internshipsOnly := flag.Bool("internships", false, "Only show internship positions")
	topPayOnly := flag.Bool("top-pay", false, "Only show jobs from top paying companies")
	debug := flag.Bool("debug", false, "Enable debug mode")
	proxyURL := flag.String("proxy", "", "Proxy URL to use")
	table := flag.Bool("table", false, "Show results in table format (only jobs with posted pay)")
	flag.Bool("no-levels", false, "Does nothing; kept so that older scripts still run")
	topPayingCompanies := flag.Bool("top-paying-companies", false, "Show the list of top paying companies")
	examples := flag.Bool("examples", false, "Show usage examples")

	// Banner control flags (two aliases for the same functionality)
	silence := flag.Bool("silence", false, "Silence the banner")
	noBanner := flag.Bool("nobanner", false, "Silence the banner (alias for -silence)")

	// URL display flag
	hyperlink := flag.Bool("hyperlink", false, "Display job URLs as clickable terminal hyperlinks (requires terminal support)")

	flag.Parse()

	if *pages < 1 {
		log.Fatal("Pages must be at least 1")
	}
	if *machine && (*examples || *topPayingCompanies) {
		log.Fatal("-json requires a job search")
	}
	if *postedPay {
		err := streamPostedPay(os.Stdin, os.Stdout, *proxyURL)
		trace.Flush()
		if err != nil {
			log.Fatal(err)
		}
		return
	}
	if *machine {
		*silence = true
		*debug = false
	}
	stream := &resultStream{out: os.Stdout}
	if *machine {
		interrupts := make(chan os.Signal, 1)
		signal.Notify(interrupts, os.Interrupt, syscall.SIGTERM)
		defer signal.Stop(interrupts)
		go func() { <-interrupts; stream.cancel(); os.Exit(130) }()
	}
	degraded := false
	// Display banner (skip if either -silence or -nobanner is set)
	ui.PrintBanner(*silence || *noBanner)

	// Handle -examples flag
	if *examples {
		printExamples()
		return
	}

	// Handle -top-paying-companies flag
	if *topPayingCompanies {
		utils.PrintTopPayingCompanies()
		return
	}

	// Validate inputs
	if *description == "" {
		log.Fatal("Description is required")
	}
	if *city != "" && *source != "linkedin" {
		log.Fatal("-city requires -source linkedin; other sources do not support city searches")
	}

	// Initialize progress tracking
	progress := &models.ScrapeProgress{
		FoundJobs: 0,
	}

	var allResults []models.SalaryInfo

	// Set sources to search - default to all working sources if not specified
	// Note: Indeed and Monster have aggressive bot protection, so we exclude them from "all"
	var sourcesToSearch []string
	if *source != "" {
		if !utils.IsValidSource(*source) {
			log.Fatal("Invalid source. Must be one of: linkedin, greenhouse, lever, ashby, monster, indeed")
		}
		sourcesToSearch = []string{*source}
	} else {
		// Search all reliable sources when none specified
		sourcesToSearch = []string{"linkedin", "greenhouse", "lever", "ashby"}
		fmt.Fprintln(os.Stderr, "Searching all sources: LinkedIn, Greenhouse, Lever, Ashby")
	}

	// Search each source
	for _, src := range sourcesToSearch {
		progress.Warnings = nil
		if *machine {
			stream.emit(src, "partial", nil, false)
			progress.OnResults = func(jobs []models.SalaryInfo) { stream.emit(src, "partial", jobs, false, progress.Warnings...) }
		}
		var results []models.SalaryInfo
		var err error

		if *debug {
			fmt.Printf("\nSearching source: %s\n", src)
		}

		results, err = searchSource(src, searchOptions{description: *description, city: *city, title: *titleKeyword, proxy: *proxyURL, remote: *remoteOnly, internships: *internshipsOnly, topPay: *topPayOnly, debug: *debug, pages: *pages, days: *days, recentDays: *recentDays, maxJobs: *maxJobs, international: *international}, progress)
		trace.Flush()

		for _, warning := range progress.Warnings {
			if warning.Code == "board_removed" {
				fmt.Fprintf(os.Stderr, "Coverage exclusion (%s): board %s no longer scanned; saved jobs for %s are retained by the tracker.\n", src, warning.Board, warning.Company)
			} else {
				fmt.Fprintf(os.Stderr, "Configuration warning (%s): board %s returned 404; saved jobs for %s are retained by the tracker.\n", src, warning.Board, warning.Company)
			}
		}
		if err != nil {
			fmt.Fprintf(os.Stderr, "Source %s: %s (%v)\n", src, models.SourceStatus(err), err)
			degraded = true
		}

		if *machine {
			stream.emit(src, models.SourceStatus(err), results, true, progress.Warnings...)
		} else if err == nil {
			fmt.Fprintf(os.Stderr, "Source %s: success (%d jobs)\n", src, len(results))
		}
		allResults = append(allResults, results...)
	}

	if *machine {
		if degraded {
			os.Exit(1)
		}
		return
	}
	// Deduplicate results if searching multiple sources
	if len(sourcesToSearch) > 1 {
		allResults = deduplicateJobs(allResults)
		if *debug {
			fmt.Printf("After deduplication: %d unique jobs\n", len(allResults))
		}
	}

	// Print results
	fmt.Printf("\nFound %d jobs with salary information\n\n", len(allResults))

	if *table {
		// Keep only jobs with posted pay
		filteredJobs := []models.SalaryInfo{}
		for _, job := range allResults {
			if job.SalaryRange != "" && job.SalaryRange != "Not Available" {
				filteredJobs = append(filteredJobs, job)
			}
		}

		// Sort jobs by salary
		sort.SliceStable(filteredJobs, func(i, j int) bool {
			salaryI := lowestPay(filteredJobs[i].SalaryRange)
			salaryJ := lowestPay(filteredJobs[j].SalaryRange)
			return salaryI > salaryJ
		})

		// Print table header
		fmt.Printf("\n\033[1m%-15s %-25s %-37s %-20s %s\033[0m\n",
			"Company Name", "Posted Pay", "Job Title", "Source", "Job URL")
		fmt.Println(strings.Repeat("-", 175))

		// Print table rows
		for _, job := range filteredJobs {
			// Salary column uses %-36s to compensate for ~11 invisible ANSI color escape chars
			fmt.Printf("\033[35m%-15s\033[0m %-34s %-37s %-20s %s\n",
				truncateString(job.Company, 14),
				ui.ColorizeSalary(job.SalaryRange),
				truncateString(job.Title, 36),
				job.Source,
				ui.FormatURL(job.URL, *hyperlink))
		}
		fmt.Println(strings.Repeat("-", 175))
		fmt.Printf("\nShowing %d jobs with posted pay\n", len(filteredJobs))
	} else {
		// Standard output format
		for _, job := range allResults {
			fmt.Printf("Company: %s\n", job.Company)
			fmt.Printf("Title: %s\n", job.Title)
			fmt.Printf("Location: %s\n", job.Location)
			fmt.Printf("Salary Range: %s\n", ui.ColorizeSalary(job.SalaryRange))
			fmt.Printf("URL: %s\n", ui.FormatURL(job.URL, *hyperlink))
			fmt.Printf("Source: %s\n", job.Source)
			fmt.Println(strings.Repeat("-", 80))
		}
	}
	if degraded {
		os.Exit(1)
	}
}

var firstAmount = regexp.MustCompile(`[0-9][0-9,]*(?:\.[0-9]+)?`)

// lowestPay is the first amount in a pay range, as a yearly figure.
func lowestPay(pay string) float64 {
	amount, _ := strconv.ParseFloat(strings.ReplaceAll(firstAmount.FindString(pay), ",", ""), 64)
	if strings.Contains(pay, "/h") {
		amount *= 2080
	}
	return amount
}

// truncateString truncates a string to the specified length and adds "..." if necessary
func truncateString(s string, length int) string {
	if len(s) <= length {
		return s
	}
	return s[:length-3] + "..."
}

// deduplicateJobs removes duplicate job listings based on company + title
// When duplicates are found, it prefers entries with salary information
func deduplicateJobs(jobs []models.SalaryInfo) []models.SalaryInfo {
	seen := make(map[string]int) // maps key to index in result slice
	var result []models.SalaryInfo

	for _, job := range jobs {
		// Create a normalized key from company + title
		key := normalizeForDedup(job.Company) + "|" + normalizeForDedup(job.Title)

		if existingIdx, exists := seen[key]; exists {
			// Duplicate found - prefer the one with salary info
			existing := result[existingIdx]
			if existing.SalaryRange == "Not Available" && job.SalaryRange != "Not Available" {
				// Replace with the one that has salary info
				result[existingIdx] = job
			}
			// Otherwise keep the existing one (first source wins)
		} else {
			// New job, add it
			seen[key] = len(result)
			result = append(result, job)
		}
	}

	return result
}

// normalizeForDedup normalizes a string for deduplication comparison
func normalizeForDedup(s string) string {
	// Convert to lowercase and remove extra whitespace
	s = strings.ToLower(strings.TrimSpace(s))
	// Remove common variations
	s = strings.ReplaceAll(s, ",", "")
	s = strings.ReplaceAll(s, ".", "")
	s = strings.ReplaceAll(s, "-", " ")
	s = strings.ReplaceAll(s, "  ", " ")
	return s
}
