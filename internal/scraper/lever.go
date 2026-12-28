package scraper

import (
	"encoding/json"
	"errors"
	"fmt"
	"math/rand"
	"net/http"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/fr4nk3nst1ner/salarysleuth/internal/client"
	"github.com/fr4nk3nst1ner/salarysleuth/internal/models"
	"github.com/fr4nk3nst1ner/salarysleuth/internal/utils"
)

const (
	leverAPIURL   = "https://api.lever.co/v0/postings"
	minLeverDelay = 1 * time.Second
	maxLeverDelay = 3 * time.Second
)

// LeverJob represents a job posting from Lever's public API
type LeverJob struct {
	optionalFieldsInvalid bool
	ID                    string `json:"id"`
	Text                  string `json:"text"` // Job title
	HostedURL             string `json:"hostedUrl"`
	ApplyURL              string `json:"applyUrl"`
	DescriptionPlain      string `json:"descriptionPlain"`
	Description           string `json:"description"` // HTML description
	Additional            string `json:"additional"`
	AdditionalPlain       string `json:"additionalPlain"`
	Categories            struct {
		Commitment string `json:"commitment"`
		Department string `json:"department"`
		Location   string `json:"location"`
		Team       string `json:"team"`
	} `json:"categories"`
	Lists []struct {
		Text    string `json:"text"`
		Content string `json:"content"`
	} `json:"lists"`
	SalaryRange *struct {
		Min      float64 `json:"min"`
		Max      float64 `json:"max"`
		Currency string  `json:"currency"`
		Interval string  `json:"interval"`
	} `json:"salaryRange"`
	WorkplaceType string `json:"workplaceType"`
	CreatedAt     int64  `json:"createdAt"`
}

// List of companies that use Lever for job postings (verified active as of Mar 2026)
var leverCompanies = []string{
	// Security-focused companies
	"sophos",
	"sysdig",
	"upguard",
	"anomali",
	"zimperium",
	"coalfire",
	"stackhawk",
	// Large tech companies with security roles
	"palantir",
	"spotify",
	"veeva",
	"zoox",
	"coupa",
	"jumpcloud",
	"hive",
	"neon",
	"canarytechnologies",
	"prosper",
	"nextgenfed",
	"greenlight",
	"mindtickle",
	"highspot",
	"kabam",
}

var removedLeverBoards = []string{"secureframe", "threatconnect", "plaid", "color"}

// ScrapeLever scrapes job listings from Lever's public API
func ScrapeLever(description string, pages int, debug bool, proxyURL string, progress *models.ScrapeProgress, topPayOnly bool) ([]models.SalaryInfo, error) {
	httpClient, clientErr := sourceClient(proxyURL)
	if clientErr != nil {
		return nil, clientErr
	}
	for _, board := range removedLeverBoards {
		progress.Warnings = append(progress.Warnings, models.SourceWarning{Code: "board_removed", Board: board, Company: formatLeverCompanyName(board)})
	}
	var results []models.SalaryInfo
	completed, failed, missing, attempted := 0, 0, 0, 0

	if debug {
		fmt.Fprintf(os.Stderr, "Searching Lever for jobs with description: %s\n", description)
	}

	for _, company := range leverCompanies {
		// Skip if not in top paying companies when filter is enabled
		if topPayOnly && !utils.IsTopPayingCompany(company, debug) {
			if debug {
				fmt.Fprintf(os.Stderr, "Skipping %s - not in top paying companies list\n", company)
			}
			continue
		}

		if debug {
			fmt.Fprintf(os.Stderr, "Fetching jobs from Lever for %s\n", company)
		}

		attempted++
		jobs, err := fetchLeverJobs(httpClient, company, debug)
		if errors.Is(err, errBoardNotFound) {
			missing++
			progress.Warnings = append(progress.Warnings, models.SourceWarning{Code: "board_not_found", Board: company, Company: formatLeverCompanyName(company)})
			progress.Update(results)
			continue
		}
		if err != nil {
			failed++
			if debug {
				fmt.Fprintf(os.Stderr, "Error fetching jobs for %s: %v\n", company, err)
			}
			if len(jobs) == 0 {
				continue
			}
		}

		if debug {
			fmt.Fprintf(os.Stderr, "Found %d total jobs for %s\n", len(jobs), company)
		}

		completed++
		// Filter and process jobs
		matchingJobs := 0
		for _, job := range jobs {
			titleLower := strings.ToLower(job.Text)
			descLower := strings.ToLower(description)
			fullTextLower := strings.ToLower(job.DescriptionPlain + " " + job.AdditionalPlain)

			matched := strings.Contains(titleLower, descLower) || strings.Contains(fullTextLower, descLower)
			if !matched {
				for _, word := range strings.Fields(descLower) {
					if len(word) >= 4 && strings.Contains(titleLower, word) {
						matched = true
						break
					}
				}
			}
			if !matched {
				continue
			}

			matchingJobs++

			// Extract salary information
			salary := extractLeverSalary(job, debug)

			// Format company name
			formattedCompany := formatLeverCompanyName(company)

			jobInfo := models.SalaryInfo{
				Company:     formattedCompany,
				Title:       job.Text,
				Location:    job.Categories.Location,
				URL:         job.HostedURL,
				SalaryRange: salary,
				Source:      "lever",
			}

			results = append(results, jobInfo)
			if debug {
				fmt.Fprintf(os.Stderr, "Added job: %s at %s (%s) - Salary: %s\n", jobInfo.Title, jobInfo.Company, jobInfo.Location, salary)
			}
		}

		if debug && matchingJobs > 0 {
			fmt.Fprintf(os.Stderr, "Found %d matching jobs for %s\n", matchingJobs, company)
		}

		progress.Update(results)

		// Add delay between companies
		delay := time.Duration(rand.Int63n(int64(maxLeverDelay-minLeverDelay))) + minLeverDelay
		if debug {
			fmt.Fprintf(os.Stderr, "Waiting %v before next company\n", delay)
		}
		sourceSleep(delay)
	}

	return results, boardCoverageError(completed, failed, missing, attempted)
}

// fetchLeverJobs fetches all job listings from a company's Lever board using the public API
func fetchLeverJobs(httpClient *http.Client, company string, debug bool) ([]LeverJob, error) {
	// Use the public JSON API endpoint
	url := fmt.Sprintf("%s/%s?mode=json", leverAPIURL, company)

	req, err := http.NewRequest("GET", url, nil)
	if err != nil {
		return nil, fmt.Errorf("failed to create request: %v", err)
	}

	// Add headers
	headers := client.GetRandomHeaders()
	for key, values := range headers {
		req.Header[key] = values
	}
	req.Header.Set("Accept", "application/json")

	resp, err := httpClient.Do(req)
	if err != nil {
		return nil, fmt.Errorf("failed to fetch jobs: %v", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode == http.StatusNotFound {
		return nil, errBoardNotFound
	}
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("received non-200 status code: %d", resp.StatusCode)
	}

	body, err := client.ReadResponseBody(resp)
	if err != nil {
		return nil, fmt.Errorf("failed to read response body: %v", err)
	}

	if debug {
		// Only print first 500 chars to avoid overwhelming output
		preview := string(body)
		if len(preview) > 500 {
			preview = preview[:500] + "..."
		}
		fmt.Fprintf(os.Stderr, "Lever API response preview:\n%s\n", preview)
	}

	// Lever returns {"ok":false,"error":"..."} for invalid/inactive boards
	if len(body) > 0 && body[0] == '{' {
		return nil, fmt.Errorf("company board not found or inactive")
	}

	var jobs []json.RawMessage
	if err := json.Unmarshal(body, &jobs); err != nil {
		return nil, fmt.Errorf("failed to parse JSON response: %v", err)
	}

	if jobs == nil {
		return nil, fmt.Errorf("missing postings array in source response")
	}
	valid := make([]LeverJob, 0, len(jobs))
	for _, raw := range jobs {
		// Required identity is strict, independently of optional API fields.
		var identity struct {
			ID        string `json:"id"`
			Text      string `json:"text"`
			HostedURL string `json:"hostedUrl"`
		}
		if err := json.Unmarshal(raw, &identity); err != nil || strings.TrimSpace(identity.ID) == "" || strings.TrimSpace(identity.Text) == "" || strings.TrimSpace(identity.HostedURL) == "" {
			continue
		}
		var job LeverJob
		if err := json.Unmarshal(raw, &job); err != nil {
			// Keep readable text for matching, but never infer salary from a
			// posting with malformed optional data. Restore verified identity.
			job.ID, job.Text, job.HostedURL = identity.ID, identity.Text, identity.HostedURL
			job.optionalFieldsInvalid = true
		}
		valid = append(valid, job)
	}
	if len(valid) != len(jobs) {
		return valid, &models.CoverageError{Completed: len(valid), Failed: len(jobs) - len(valid)}
	}
	return valid, nil
}

// extractLeverSalary extracts salary information from a Lever job posting
func extractLeverSalary(job LeverJob, debug bool) string {
	if job.optionalFieldsInvalid {
		return "Not Available"
	}
	// First, check the structured salary range field
	if job.SalaryRange != nil && job.SalaryRange.Max > 0 {
		min := job.SalaryRange.Min
		max := job.SalaryRange.Max
		currency := strings.ToUpper(strings.TrimSpace(job.SalaryRange.Currency))
		if currency == "" {
			currency = "USD"
		}
		prefix := currency + " "
		if currency == "USD" {
			prefix = "$"
		}
		interval := job.SalaryRange.Interval
		if interval == "" {
			interval = "year"
		}

		// Format salary range
		if min > 0 && min != max {
			return fmt.Sprintf("%s%s - %s%s/%s", prefix, formatNumber(min), prefix, formatNumber(max), interval)
		}
		return fmt.Sprintf("%s%s/%s", prefix, formatNumber(max), interval)
	}

	// If no structured salary, search in the text content
	fullText := job.DescriptionPlain + " " + job.AdditionalPlain
	for _, list := range job.Lists {
		fullText += " " + list.Text + " " + list.Content
	}

	if salaryMatch := utils.FindSalaryInText(fullText); salaryMatch != "" {
		if debug {
			fmt.Fprintf(os.Stderr, "Found salary in text: %s\n", salaryMatch)
		}
		return salaryMatch
	}

	return "Not Available"
}

// formatNumber preserves fractional amounts and whole-dollar comma formatting.
func formatNumber(n float64) string {
	parts := strings.SplitN(strconv.FormatFloat(n, 'f', -1, 64), ".", 2)
	str := parts[0]
	result := ""
	if strings.HasPrefix(str, "-") {
		result, str = "-", str[1:]
	}
	for i, c := range str {
		if i > 0 && (len(str)-i)%3 == 0 {
			result += ","
		}
		result += string(c)
	}
	if len(parts) == 2 {
		result += "." + parts[1]
		if len(parts[1]) == 1 {
			result += "0"
		}
	}
	return result
}

// formatLeverCompanyName formats a company slug to a proper display name
func formatLeverCompanyName(slug string) string {
	specialNames := map[string]string{
		"sophos":             "Sophos",
		"sysdig":             "Sysdig",
		"secureframe":        "Secureframe",
		"upguard":            "UpGuard",
		"anomali":            "Anomali",
		"threatconnect":      "ThreatConnect",
		"zimperium":          "Zimperium",
		"coalfire":           "Coalfire",
		"stackhawk":          "StackHawk",
		"palantir":           "Palantir",
		"spotify":            "Spotify",
		"veeva":              "Veeva Systems",
		"plaid":              "Plaid",
		"zoox":               "Zoox",
		"coupa":              "Coupa",
		"jumpcloud":          "JumpCloud",
		"hive":               "Hive",
		"neon":               "Neon",
		"canarytechnologies": "Canary Technologies",
		"prosper":            "Prosper",
		"nextgenfed":         "NextGen Federal Systems",
		"greenlight":         "Greenlight",
		"mindtickle":         "MindTickle",
		"highspot":           "Highspot",
		"color":              "Color Health",
		"kabam":              "Kabam",
	}

	if name, ok := specialNames[slug]; ok {
		return name
	}

	// Default: capitalize first letter of each word
	words := strings.Split(slug, "-")
	for i, word := range words {
		if len(word) > 0 {
			words[i] = strings.ToUpper(string(word[0])) + word[1:]
		}
	}
	return strings.Join(words, " ")
}
