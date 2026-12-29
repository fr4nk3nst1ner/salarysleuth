package scraper

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math/rand"
	"net/http"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/fr4nk3nst1ner/salarysleuth/internal/models"
	"github.com/fr4nk3nst1ner/salarysleuth/internal/utils"
)

const (
	ashbyAPIURL = "https://api.ashbyhq.com/posting-api/job-board"
	// Boards read at the same time. Each holds full job descriptions, so one at
	// a time would take longer than a visitor's search may.
	ashbyWorkers  = 4
	minAshbyDelay = 200 * time.Millisecond
	maxAshbyDelay = 500 * time.Millisecond
	maxAshbyBoard = 64 << 20 // OpenAI's board, the largest, is 15 MB.
)

type ashbyBoard struct{ slug, company string }

// Companies that publish their jobs on Ashby (verified active December 2026).
// The names match LinkedIn's, so that its copies of these jobs can be left out.
var ashbyBoards = []ashbyBoard{
	// Security
	{"1password", "1Password"}, {"armadin", "Armadin"}, {"drata", "Drata"}, {"hackerone", "HackerOne"},
	{"horizon3ai", "Horizon3.ai"}, {"irregular", "Irregular"}, {"materialsecurity", "Material Security"},
	{"oneleet", "Oneleet"}, {"opal", "Opal Security"}, {"persona", "Persona"}, {"sardine", "Sardine"},
	{"semgrep", "Semgrep"}, {"snyk", "Snyk"}, {"socket", "Socket"}, {"socure", "Socure"}, {"vanta", "Vanta"},
	// AI
	{"openai", "OpenAI"}, {"abridge", "Abridge"}, {"ambiencehealthcare", "Ambience Healthcare"},
	{"baseten", "Baseten"}, {"braintrust", "Braintrust"}, {"cartesia", "Cartesia"}, {"cognition", "Cognition"},
	{"cohere", "Cohere"}, {"decagon", "Decagon"}, {"deepgram", "Deepgram"}, {"elevenlabs", "ElevenLabs"},
	{"fireworks", "Fireworks AI"}, {"granola", "Granola"}, {"harvey", "Harvey"}, {"langchain", "LangChain"},
	{"modal", "Modal"}, {"openrouter", "OpenRouter"}, {"perplexity", "Perplexity"},
	{"physicalintelligence", "Physical Intelligence"}, {"pinecone", "Pinecone"}, {"reflectionai", "Reflection AI"},
	{"replit", "Replit"}, {"runway", "Runway"}, {"sierra", "Sierra"}, {"suno", "Suno"},
	{"synthesia", "Synthesia"}, {"thinkingmachines", "Thinking Machines Lab"}, {"writer", "WRITER"},
	// Infrastructure and developer tools
	{"astronomer", "Astronomer"}, {"clickhouse", "ClickHouse"}, {"cribl", "Cribl"}, {"crusoe", "Crusoe"},
	{"ditto", "Ditto"}, {"docker", "Docker, Inc"}, {"doppler", "Doppler"}, {"hex", "Hex"},
	{"incident", "incident.io"}, {"lambda", "Lambda"}, {"livekit", "LiveKit"}, {"motherduck", "MotherDuck"},
	{"posthog", "PostHog"}, {"railway", "Railway"}, {"redis", "Redis"}, {"render", "Render"},
	{"sentry", "Sentry"}, {"snowflake", "Snowflake"}, {"supabase", "Supabase"}, {"temporal", "Temporal Technologies"},
	{"warp", "Warp"}, {"workos", "WorkOS"},
	// Other technology companies
	{"airwallex", "Airwallex"}, {"alchemy", "Alchemy"}, {"ashby", "Ashby"}, {"attio", "Attio"},
	{"benchling", "Benchling"}, {"clickup", "ClickUp"}, {"commure", "Commure"}, {"eightsleep", "Eight Sleep"},
	{"headway", "Headway"}, {"kraken.com", "Kraken"}, {"lemonade", "Lemonade"}, {"lightspark", "Lightspark"},
	{"linear", "Linear"}, {"moderntreasury", "Modern Treasury"}, {"multiverse", "Multiverse"},
	{"nerdwallet", "NerdWallet"}, {"nooks", "Nooks"}, {"notion", "Notion"}, {"opensea", "OpenSea"},
	{"paradigm", "Paradigm"}, {"patreon", "Patreon"}, {"phantom", "Phantom"}, {"plaid", "Plaid"},
	{"pylon", "Pylon"}, {"quora", "Quora"}, {"ramp", "Ramp"}, {"rula", "Rula"}, {"saronic", "Saronic Technologies"},
	{"skydio", "Skydio"}, {"sprig", "Sprig"}, {"strava", "Strava"}, {"substack", "Substack"},
	{"tennr", "Tennr"}, {"uniswap", "Uniswap Labs"}, {"watershed", "Watershed"}, {"zapier", "Zapier"},
	{"zip", "Zip"},
	// Found through their LinkedIn listings, December 2026
	{"crosby", "Crosby"},
	{"norm", "Norm"},
	{"cape", "Cape"},
	{"outset", "Outset"},
	{"tradinghub", "TradingHub"},
	{"iterable", "Iterable"},
	{"seon", "SEON"},
	{"radai", "Rad AI"},
	{"replicant", "Replicant"},
	{"lio", "Lio"},
	{"fluidstack", "Fluidstack"},
	{"valon", "Valon"},
	{"sovera", "Sovera Corporation"},
	{"block-labs", "Block Labs"},
	{"conduct", "Conduct"},
	{"gr8-tech", "GR8_TECH"},
	{"handshake", "Handshake"},
	{"collective", "Collective"},
	{"roadrunner", "Roadrunner"},
	{"fortreum", "Fortreum"},
}

type ashbyAddress struct {
	PostalAddress struct {
		Country string `json:"addressCountry"`
	} `json:"postalAddress"`
}

type ashbyPay struct {
	Type     string  `json:"compensationType"`
	Interval string  `json:"interval"`
	Currency string  `json:"currencyCode"`
	Min      float64 `json:"minValue"`
	Max      float64 `json:"maxValue"`
}

type ashbyJob struct {
	Title              string       `json:"title"`
	JobURL             string       `json:"jobUrl"`
	Listed             *bool        `json:"isListed"`
	PublishedAt        string       `json:"publishedAt"`
	Location           string       `json:"location"`
	Address            ashbyAddress `json:"address"`
	WorkplaceType      string       `json:"workplaceType"`
	DescriptionPlain   string       `json:"descriptionPlain"`
	SecondaryLocations []struct {
		Location string       `json:"location"`
		Address  ashbyAddress `json:"address"`
	} `json:"secondaryLocations"`
	Compensation struct {
		Tiers []struct {
			Components []ashbyPay `json:"components"`
		} `json:"compensationTiers"`
		Summary []ashbyPay `json:"summaryComponents"`
	} `json:"compensation"`
}

// ScrapeAshby reads the public job boards of companies that use Ashby.
func ScrapeAshby(description string, pages int, debug bool, proxyURL string, progress *models.ScrapeProgress, topPayOnly bool) ([]models.SalaryInfo, error) {
	httpClient, err := tracedClient(proxyURL)
	if err != nil {
		return nil, err
	}
	var boards []ashbyBoard
	for _, board := range ashbyBoards {
		if !topPayOnly || utils.IsTopPayingCompany(board.company) {
			boards = append(boards, board)
		}
	}

	var (
		lock                       sync.Mutex
		workers                    sync.WaitGroup
		results                    []models.SalaryInfo
		completed, failed, missing int
	)
	next := make(chan ashbyBoard)
	for range ashbyWorkers {
		workers.Add(1)
		go func() {
			defer workers.Done()
			for board := range next {
				jobs, err := fetchAshbyJobs(httpClient, board, description)
				if debug {
					fmt.Fprintf(os.Stderr, "Ashby: %d matching jobs for %s (%v)\n", len(jobs), board.company, err)
				}
				lock.Lock()
				switch {
				case errors.Is(err, errBoardNotFound):
					missing++
					progress.Warnings = append(progress.Warnings, models.SourceWarning{Code: "board_not_found", Board: board.slug, Company: board.company})
				case err != nil:
					failed++
				default:
					completed++
				}
				results = append(results, jobs...)
				progress.Update(results)
				lock.Unlock()
				sourceSleep(minAshbyDelay + time.Duration(rand.Int63n(int64(maxAshbyDelay-minAshbyDelay))))
			}
		}()
	}
	for _, board := range boards {
		next <- board
	}
	close(next)
	workers.Wait()
	return results, boardCoverageError(completed, failed, missing, len(boards))
}

// fetchAshbyJobs returns a board's matching jobs. It reads the reply one job at
// a time, because a whole board can take many megabytes.
func fetchAshbyJobs(httpClient *http.Client, board ashbyBoard, description string) ([]models.SalaryInfo, error) {
	req, err := http.NewRequest("GET", fmt.Sprintf("%s/%s?includeCompensation=true", ashbyAPIURL, board.slug), nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Accept", "application/json")
	req.Header.Set("User-Agent", "salarysleuth")
	resp, err := httpClient.Do(req)
	if err != nil {
		return nil, fmt.Errorf("failed to fetch jobs: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusNotFound {
		return nil, errBoardNotFound
	}
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("received non-200 status code: %d", resp.StatusCode)
	}

	decoder := json.NewDecoder(io.LimitReader(resp.Body, maxAshbyBoard))
	if token, err := decoder.Token(); err != nil || token != json.Delim('{') {
		return nil, fmt.Errorf("unexpected reply from job board")
	}
	var found []models.SalaryInfo
	read, unreadable, listed := 0, 0, false
	for decoder.More() {
		key, err := decoder.Token()
		if err != nil {
			return found, err
		}
		if key != "jobs" {
			var skipped json.RawMessage
			if err := decoder.Decode(&skipped); err != nil {
				return found, err
			}
			continue
		}
		if token, err := decoder.Token(); err != nil || token != json.Delim('[') {
			return found, fmt.Errorf("missing jobs array in source response")
		}
		listed = true
		for decoder.More() {
			var raw json.RawMessage
			if err := decoder.Decode(&raw); err != nil {
				return found, err
			}
			read++
			info, ok := readAshbyJob(raw, board.company, description)
			if !ok {
				unreadable++
			} else if info != nil {
				found = append(found, *info)
			}
		}
		if _, err := decoder.Token(); err != nil {
			return found, err
		}
	}
	if _, err := decoder.Token(); err != nil {
		return found, err
	}
	if !listed {
		return found, fmt.Errorf("missing jobs array in source response")
	}
	if unreadable > 0 {
		return found, &models.CoverageError{Completed: read - unreadable, Failed: unreadable}
	}
	return found, nil
}

// readAshbyJob returns nil for a job that doesn't match, and false for one that
// can't be read.
func readAshbyJob(raw json.RawMessage, company, description string) (*models.SalaryInfo, bool) {
	var identity struct {
		Title  string `json:"title"`
		JobURL string `json:"jobUrl"`
	}
	if json.Unmarshal(raw, &identity) != nil || strings.TrimSpace(identity.Title) == "" || strings.TrimSpace(identity.JobURL) == "" {
		return nil, false
	}
	if !utils.TitleMatches(identity.Title, description) {
		return nil, true
	}
	info := &models.SalaryInfo{Company: company, Title: strings.TrimSpace(identity.Title), URL: identity.JobURL, SalaryRange: "Not Available", Source: "ashby"}
	var job ashbyJob
	if json.Unmarshal(raw, &job) != nil {
		return info, true // Never guess pay from a posting with malformed details.
	}
	if job.Listed != nil && !*job.Listed {
		return nil, true
	}
	info.Location = job.place()
	info.Posted = utils.PostedDayIn(job.PublishedAt)
	info.Details = utils.ReadDetails(job.DescriptionPlain)
	if pay := job.pay(!utils.IsInternational(info.Location)); pay != "" {
		info.SalaryRange = pay
	}
	return info, true
}

// place lists every location, with the country where the name alone would be
// taken for the wrong side of the border.
func (j ashbyJob) place() string {
	var places []string
	seen := make(map[string]bool)
	add := func(name, country string) {
		name = strings.TrimSpace(name)
		if name == "" || seen[name] {
			return
		}
		seen[name] = true
		abroad := utils.IsInternational(name)
		switch {
		case country == "United States" && abroad:
			name += ", US"
		case country != "" && country != "United States" && !abroad:
			name += ", " + country
		}
		places = append(places, name)
	}
	add(j.Location, j.Address.PostalAddress.Country)
	for _, other := range j.SecondaryLocations {
		add(other.Location, other.Address.PostalAddress.Country)
	}
	where := strings.Join(places, "; ")
	if j.WorkplaceType == "Remote" && !strings.Contains(strings.ToLower(where), "remote") {
		where = strings.TrimPrefix(where+"; Remote", "; ")
	}
	return where
}

// pay covers every salary tier in one currency. A job open in several countries
// has a tier for each, so prefer US dollars for one open in the United States.
func (j ashbyJob) pay(inUS bool) string {
	parts := append([]ashbyPay(nil), j.Compensation.Summary...)
	for _, tier := range j.Compensation.Tiers {
		parts = append(parts, tier.Components...)
	}
	var chosen *ashbyPay
	for i, part := range parts {
		if part.Type != "Salary" || part.Max <= 0 || part.Currency == "" || (part.Interval != "1 YEAR" && part.Interval != "1 HOUR") {
			continue
		}
		if chosen == nil || (inUS && part.Currency == "USD" && chosen.Currency != "USD") {
			chosen = &parts[i]
		}
	}
	if chosen == nil {
		return utils.FindSalaryInText(j.DescriptionPlain)
	}
	low, high := chosen.Min, chosen.Max
	for _, part := range parts {
		if part.Type == "Salary" && part.Currency == chosen.Currency && part.Interval == chosen.Interval && part.Max > 0 {
			high = max(high, part.Max)
			if part.Min > 0 && (low <= 0 || part.Min < low) {
				low = part.Min
			}
		}
	}
	symbol, known := map[string]string{"USD": "$", "CAD": "CA$", "AUD": "A$", "GBP": "£", "EUR": "€"}[chosen.Currency]
	if !known {
		symbol = chosen.Currency + " "
	}
	per := ""
	if chosen.Interval == "1 HOUR" {
		per = "/hr"
	}
	if low > 0 && low != high {
		return symbol + formatNumber(low) + " - " + symbol + formatNumber(high) + per
	}
	return symbol + formatNumber(high) + per
}
