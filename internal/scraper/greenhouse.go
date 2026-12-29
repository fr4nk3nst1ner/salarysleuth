package scraper

import (
	"compress/gzip"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math/rand"
	"net/http"
	"os"
	"strings"
	"time"

	"github.com/fr4nk3nst1ner/salarysleuth/internal/client"
	"github.com/fr4nk3nst1ner/salarysleuth/internal/models"
	"github.com/fr4nk3nst1ner/salarysleuth/internal/utils"
)

const (
	greenhouseAPIURL   = "https://api.greenhouse.io/v1/boards"
	minGreenhouseDelay = 200 * time.Millisecond
	maxGreenhouseDelay = 500 * time.Millisecond
	// Above this many matches, read one page with every job instead.
	maxGreenhouseDetails = 10
)

// GreenhouseJobsResponse represents the response from the Greenhouse jobs API
type GreenhouseJobsResponse struct {
	Jobs []GreenhouseJob `json:"jobs"`
}

// GreenhouseJob represents a job posting from Greenhouse
type GreenhouseJob struct {
	optionalFieldsInvalid bool
	ID                    int64  `json:"id"`
	Title                 string `json:"title"`
	AbsoluteURL           string `json:"absolute_url"`
	Location              struct {
		Name string `json:"name"`
	} `json:"location"`
	Content  string `json:"content"` // HTML content (only in single job response)
	Metadata []struct {
		ID        int64  `json:"id"`
		Name      string `json:"name"`
		ValueType string `json:"value_type"`
		Value     any    `json:"value"`
	} `json:"metadata"`
}

// GreenhouseJobDetail represents a detailed job posting from Greenhouse
type GreenhouseJobDetail struct {
	ID          int64  `json:"id"`
	Title       string `json:"title"`
	AbsoluteURL string `json:"absolute_url"`
	Location    struct {
		Name string `json:"name"`
	} `json:"location"`
	Content  string `json:"content"`
	Metadata []struct {
		ID        int64  `json:"id"`
		Name      string `json:"name"`
		ValueType string `json:"value_type"`
		Value     any    `json:"value"`
	} `json:"metadata"`
}

// Tech and security companies that publish their jobs on Greenhouse
var greenhouseCompanies = []string{
	"discord",
	"airbnb",
	"pinterest",
	"dropbox",
	"instacart",
	"lyft",
	"stripe",
	"coinbase",
	"robinhood",
	"figma",
	"airtable",
	"gitlab",
	"twitch",
	"affirm",
	"brex",
	"ramp",
	"chime",
	"gusto",
	"lattice",
	"vercel",
	"datadog",
	"mongodb",
	"elastic",
	"databricks",
	"calendly",
	"asana",
	"webflow",
	"anthropic",
	"censys",
	"toast",
	"bishopfox",
	"specterops",
	"praetorian",
	"synack",
	"bugcrowd",
	"cobaltio",
	"sentinellabs",
	"wizinc",
	"okta",
	"cloudflare",
	"zscaler",
	"tanium",
	"huntress",
	"expel",
	"chainguard",
	"dragos",
	"recordedfuture",
	"axonius",
	"orcasecurity",
	"bitwarden",
	"safebreach",
	"corelight",
	"securityscorecard",
	"sumologic",
	"reddit",
	"roblox",
	"scaleai",
	"spacex",
	"andurilindustries",
	"block",
	"verkada",
	"nuro",
	"waymo",
	"rubrik",
	"grafanalabs",
	"mercury",
	"tailscale",
	"fastly",
	"twilio",
	"duolingo",
	"pagerduty",
	"samsara",
	"squarespace",
	"snorkelai",
	"coreweave",
	"togetherai",
}

var removedGreenhouseBoards = []string{"doordash", "notion", "canva", "snap", "square", "rippling", "hashicorp", "confluent", "snowflake", "dbt", "miro", "loom", "zapier", "monday", "clickup", "linear", "retool", "framer"}

// ScrapeGreenhouse scrapes job listings from Greenhouse job boards
func ScrapeGreenhouse(description string, pages int, debug bool, proxyURL string, progress *models.ScrapeProgress, topPayOnly bool) ([]models.SalaryInfo, error) {
	httpClient, clientErr := sourceClient(proxyURL)
	if clientErr != nil {
		return nil, clientErr
	}
	for _, board := range removedGreenhouseBoards {
		progress.Warnings = append(progress.Warnings, models.SourceWarning{Code: "board_removed", Board: board, Company: formatCompanyName(board)})
	}
	var results []models.SalaryInfo
	completed, failed, missing, attempted := 0, 0, 0, 0

	if debug {
		fmt.Fprintf(os.Stderr, "Searching Greenhouse for jobs with description: %s\n", description)
	}

	for _, company := range greenhouseCompanies {
		// Skip if not in top paying companies when filter is enabled
		if topPayOnly && !utils.IsTopPayingCompany(company, debug) {
			if debug {
				fmt.Fprintf(os.Stderr, "Skipping %s - not in top paying companies list\n", company)
			}
			continue
		}

		if debug {
			fmt.Fprintf(os.Stderr, "Fetching jobs from Greenhouse for %s\n", company)
		}

		attempted++
		jobs, err := fetchGreenhouseJobs(httpClient, company, debug)
		if errors.Is(err, errBoardNotFound) {
			missing++
			progress.Warnings = append(progress.Warnings, models.SourceWarning{Code: "board_not_found", Board: company, Company: formatCompanyName(company)})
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
		// Filter jobs by description and process them
		matchingJobs := 0
		wanted := make(map[int64]bool)
		for _, job := range jobs {
			if utils.TitleMatches(job.Title, description) && !job.optionalFieldsInvalid {
				wanted[job.ID] = true
			}
		}
		pay := greenhousePay(httpClient, company, wanted, debug)
		for _, job := range jobs {
			matched := utils.TitleMatches(job.Title, description)
			if !matched {
				continue
			}

			matchingJobs++

			salary := pay[job.ID]
			if salary == "" {
				salary = "Not Available"
			}

			// Format company name with proper capitalization
			formattedCompany := formatCompanyName(company)

			jobInfo := models.SalaryInfo{
				Company:     formattedCompany,
				Title:       job.Title,
				Location:    job.Location.Name,
				URL:         job.AbsoluteURL,
				SalaryRange: salary,
				Source:      "greenhouse",
			}

			results = append(results, jobInfo)
			if debug {
				fmt.Fprintf(os.Stderr, "Added job: %s at %s (%s)\n", jobInfo.Title, jobInfo.Company, jobInfo.Location)
			}
		}

		if debug && matchingJobs > 0 {
			fmt.Fprintf(os.Stderr, "Found %d matching jobs for %s\n", matchingJobs, company)
		}

		progress.Update(results)

		// Add delay between companies to be respectful
		delay := time.Duration(rand.Int63n(int64(maxGreenhouseDelay-minGreenhouseDelay))) + minGreenhouseDelay
		if debug {
			fmt.Fprintf(os.Stderr, "Waiting %v before next company\n", delay)
		}
		sourceSleep(delay)
	}

	return results, boardCoverageError(completed, failed, missing, attempted)
}

// fetchGreenhouseJobs fetches all job listings from a company's Greenhouse board
func fetchGreenhouseJobs(httpClient *http.Client, company string, debug bool) ([]GreenhouseJob, error) {
	url := fmt.Sprintf("%s/%s/jobs", greenhouseAPIURL, company)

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
		fmt.Fprintf(os.Stderr, "Greenhouse API response preview:\n%s\n", preview)
	}

	var jobsResponse struct {
		Jobs []json.RawMessage `json:"jobs"`
	}
	if err := json.Unmarshal(body, &jobsResponse); err != nil {
		return nil, fmt.Errorf("failed to parse JSON response: %v", err)
	}

	if jobsResponse.Jobs == nil {
		return nil, fmt.Errorf("missing jobs array in source response")
	}
	valid := make([]GreenhouseJob, 0, len(jobsResponse.Jobs))
	for _, raw := range jobsResponse.Jobs {
		var identity struct {
			ID          int64  `json:"id"`
			Title       string `json:"title"`
			AbsoluteURL string `json:"absolute_url"`
		}
		if err := json.Unmarshal(raw, &identity); err != nil || identity.ID <= 0 || strings.TrimSpace(identity.Title) == "" || strings.TrimSpace(identity.AbsoluteURL) == "" {
			continue
		}
		var job GreenhouseJob
		if err := json.Unmarshal(raw, &job); err != nil {
			job.ID, job.Title, job.AbsoluteURL = identity.ID, identity.Title, identity.AbsoluteURL
			job.optionalFieldsInvalid = true
		}
		valid = append(valid, job)
	}
	if len(valid) != len(jobsResponse.Jobs) {
		return valid, &models.CoverageError{Completed: len(valid), Failed: len(jobsResponse.Jobs) - len(valid)}
	}
	return valid, nil
}

// greenhousePay returns the pay posted for the wanted jobs.
func greenhousePay(httpClient *http.Client, company string, wanted map[int64]bool, debug bool) map[int64]string {
	pay := make(map[int64]string)
	if len(wanted) <= maxGreenhouseDetails {
		for id := range wanted {
			if detail, err := fetchGreenhouseJobDetail(httpClient, company, id, debug); err == nil {
				pay[id] = detail.pay()
			}
		}
		return pay
	}
	req, err := http.NewRequest("GET", fmt.Sprintf("%s/%s/jobs?content=true", greenhouseAPIURL, company), nil)
	if err != nil {
		return pay
	}
	req.Header.Set("Accept", "application/json")
	resp, err := httpClient.Do(req)
	if err != nil {
		return pay
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return pay
	}
	// Large boards send 40 MB, so read one job at a time.
	var body io.Reader = resp.Body
	if resp.Header.Get("Content-Encoding") == "gzip" {
		if body, err = gzip.NewReader(resp.Body); err != nil {
			return pay
		}
	}
	decoder := json.NewDecoder(body)
	for {
		token, err := decoder.Token()
		if err != nil {
			return pay
		}
		if token == "jobs" {
			break
		}
	}
	if _, err := decoder.Token(); err != nil {
		return pay
	}
	for decoder.More() {
		var raw json.RawMessage
		if decoder.Decode(&raw) != nil {
			return pay
		}
		var detail GreenhouseJobDetail
		if json.Unmarshal(raw, &detail) == nil && wanted[detail.ID] {
			pay[detail.ID] = detail.pay()
		}
	}
	return pay
}

func (d *GreenhouseJobDetail) pay() string {
	if pay := utils.FindSalaryInText(d.Content); pay != "" {
		return pay
	}
	for _, field := range d.Metadata {
		name := strings.ToLower(field.Name)
		if value, ok := field.Value.(string); ok && value != "" && (strings.Contains(name, "salary") || strings.Contains(name, "compensation")) {
			return value
		}
	}
	return ""
}

// fetchGreenhouseJobDetail fetches detailed job information including content
func fetchGreenhouseJobDetail(httpClient *http.Client, company string, jobID int64, debug bool) (*GreenhouseJobDetail, error) {
	url := fmt.Sprintf("%s/%s/jobs/%d", greenhouseAPIURL, company, jobID)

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
		return nil, fmt.Errorf("failed to fetch job detail: %v", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("received non-200 status code: %d", resp.StatusCode)
	}

	body, err := client.ReadResponseBody(resp)
	if err != nil {
		return nil, fmt.Errorf("failed to read response body: %v", err)
	}

	var jobDetail GreenhouseJobDetail
	if err := json.Unmarshal(body, &jobDetail); err != nil {
		return nil, fmt.Errorf("failed to parse JSON response: %v", err)
	}

	return &jobDetail, nil
}

// formatCompanyName formats a company slug to a proper display name
func formatCompanyName(slug string) string {
	// Special cases for company names
	specialNames := map[string]string{
		"discord":           "Discord",
		"airbnb":            "Airbnb",
		"pinterest":         "Pinterest",
		"dropbox":           "Dropbox",
		"instacart":         "Instacart",
		"doordash":          "DoorDash",
		"lyft":              "Lyft",
		"stripe":            "Stripe",
		"coinbase":          "Coinbase",
		"robinhood":         "Robinhood",
		"figma":             "Figma",
		"notion":            "Notion",
		"airtable":          "Airtable",
		"canva":             "Canva",
		"gitlab":            "GitLab",
		"twitch":            "Twitch",
		"snap":              "Snap",
		"square":            "Square",
		"affirm":            "Affirm",
		"brex":              "Brex",
		"ramp":              "Ramp",
		"chime":             "Chime",
		"gusto":             "Gusto",
		"rippling":          "Rippling",
		"lattice":           "Lattice",
		"vercel":            "Vercel",
		"hashicorp":         "HashiCorp",
		"datadog":           "Datadog",
		"mongodb":           "MongoDB",
		"elastic":           "Elastic",
		"confluent":         "Confluent",
		"snowflake":         "Snowflake",
		"databricks":        "Databricks",
		"dbt":               "dbt Labs",
		"miro":              "Miro",
		"loom":              "Loom",
		"calendly":          "Calendly",
		"zapier":            "Zapier",
		"asana":             "Asana",
		"monday":            "monday.com",
		"clickup":           "ClickUp",
		"linear":            "Linear",
		"retool":            "Retool",
		"webflow":           "Webflow",
		"framer":            "Framer",
		"bishopfox":         "Bishop Fox",
		"specterops":        "SpecterOps",
		"cobaltio":          "Cobalt",
		"sentinellabs":      "SentinelOne",
		"wizinc":            "Wiz",
		"recordedfuture":    "Recorded Future",
		"orcasecurity":      "Orca Security",
		"safebreach":        "SafeBreach",
		"securityscorecard": "SecurityScorecard",
		"sumologic":         "Sumo Logic",
		"scaleai":           "Scale AI",
		"spacex":            "SpaceX",
		"andurilindustries": "Anduril Industries",
		"grafanalabs":       "Grafana Labs",
		"pagerduty":         "PagerDuty",
		"snorkelai":         "Snorkel AI",
		"coreweave":         "CoreWeave",
		"togetherai":        "Together AI",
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
