package scraper

import (
	"fmt"
	"math/rand"
	"net/http"
	"net/http/cookiejar"
	"net/url"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/PuerkitoBio/goquery"
	"github.com/fr4nk3nst1ner/salarysleuth/internal/client"
	"github.com/fr4nk3nst1ner/salarysleuth/internal/models"
	"github.com/fr4nk3nst1ner/salarysleuth/internal/utils"
)

const (
	linkedinJobSearchURL = "https://www.linkedin.com/jobs-guest/jobs/api/seeMoreJobPostings/search"
	linkedinBaseURL      = "https://www.linkedin.com"
	maxRetries           = 3
	worldwide            = "Worldwide"
	linkedinPageSize     = 10 // Fixed by LinkedIn. A larger step skips jobs.
	minDelay             = 1200 * time.Millisecond
	maxDelay             = 2 * time.Second
	rateLimitDelay       = 15 * time.Second
	rotatingDelay        = 500 * time.Millisecond // Each request has another address.
)

// getLinkedInHeaders returns headers that mimic a mobile browser
func getLinkedInHeaders(referer string) http.Header {
	headers := http.Header{}

	// Use mobile user agent
	headers.Set("User-Agent", client.MobileUserAgents[rand.Intn(len(client.MobileUserAgents))])

	// Common mobile headers
	headers.Set("Accept", "text/html,application/xhtml+xml,application/xml;q=0.9,*/*;q=0.8")
	headers.Set("Accept-Language", "en-US,en;q=0.9")
	headers.Set("Accept-Encoding", "gzip")
	headers.Set("Connection", "keep-alive")
	headers.Set("Upgrade-Insecure-Requests", "1")
	headers.Set("Sec-Fetch-Site", "same-origin")
	headers.Set("Sec-Fetch-Mode", "navigate")
	headers.Set("Sec-Fetch-User", "?1")
	headers.Set("Sec-Fetch-Dest", "document")
	headers.Set("Sec-Ch-Ua-Mobile", "?1")
	headers.Set("Sec-Ch-Ua-Platform", `"Android"`)

	// Add referer if provided
	if referer != "" {
		headers.Set("Referer", referer)
	}

	return headers
}

// ScrapeLinkedIn scrapes job listings from LinkedIn
func ScrapeLinkedIn(description, city, titleKeyword string, remoteOnly, internshipsOnly, topPayOnly bool, pages int, debug bool, proxyURL string, progress *models.ScrapeProgress, options LinkedInOptions) ([]models.SalaryInfo, error) {
	// Create HTTP client with cookie support
	jar, err := cookiejar.New(nil)
	if err != nil {
		return nil, fmt.Errorf("failed to create cookie jar: %v", err)
	}

	httpClient, clientErr := linkedInClient(proxyURL)
	if clientErr != nil {
		return nil, clientErr
	}
	httpClient.Jar = jar

	var results []models.SalaryInfo
	seen := make(map[string]bool)
	completed, failed := 0, 0
	searches, short := linkedInSearches(description, city, remoteOnly, options)
	for i, search := range searches {
		failures, repeats, limit := 0, 0, pages
		if city == "" && search.Get("location") == worldwide {
			limit = (pages + 3) / 4 // The United States comes first.
		}
		// One page at a time: LinkedIn refuses bursts, and the end isn't known ahead.
		for page := 0; page < limit && failures < 2 && repeats < 2; page++ {
			if page > 0 {
				search.Set("start", strconv.Itoa(page*linkedinPageSize))
			}
			searchURL := linkedinJobSearchURL + "?" + search.Encode()
			if debug {
				fmt.Fprintf(os.Stderr, "Scraping page %d: %s\n", page+1, searchURL)
			}
			doc, err := fetchPageWithRetries(httpClient, searchURL, linkedInPause(proxyURL), page > 0, debug)
			if err != nil {
				failures++
				failed++
				continue
			}
			failures = 0
			if doc.Find("div.base-card").Length() == 0 {
				completed++
				break // No more results.
			}

			// Find job listings
			validCards, before := 0, len(results)
			doc.Find("div.base-card").Each(func(i int, s *goquery.Selection) {
				// Skip blurred content
				if s.HasClass("blurred-content") || s.Parent().HasClass("blurred-content") || s.Find("div.blurred-content").Length() > 0 {
					if debug {
						fmt.Fprintf(os.Stderr, "Skipping blurred job card\n")
					}
					return
				}

				title := strings.TrimSpace(s.Find("h3.base-search-card__title").Text())
				company := strings.TrimSpace(s.Find("h4.base-search-card__subtitle").Text())
				location := strings.TrimSpace(s.Find("span.job-search-card__location").Text())
				jobURL, _ := s.Find("a.base-card__full-link").Attr("href")

				jobURL = strings.SplitN(jobURL, "?", 2)[0] // The rest only tracks this search.

				if title == "" || company == "" || jobURL == "" {
					return
				}
				validCards++
				if !utils.IsValidJob(title, location, titleKeyword, remoteOnly, internshipsOnly, topPayOnly, company) {
					return
				}

				// Clean up company name
				companyName := strings.Split(company, "\n")[0]
				companyName = strings.TrimSpace(companyName)

				// Look for salary information
				var salary string

				// Try the dedicated salary element first
				salaryElem := s.Find("span.job-search-card__salary-info")
				if salaryElem.Length() > 0 {
					salary = strings.TrimSpace(salaryElem.Text())
				}

				// If no salary found, try other sections
				if salary == "" {
					salary = findSalaryInJobCard(s)
				}

				// If no salary found, mark as not available
				if salary == "" {
					salary = "Not Available"
				}

				jobInfo := models.SalaryInfo{
					Company:     companyName,
					Title:       title,
					Location:    location,
					URL:         jobURL,
					SalaryRange: salary,
					Source:      "linkedin",
					Posted:      utils.PostedDayIn(s.Find("time").First().AttrOr("datetime", "")),
				}

				if id := jobPostingID(jobURL); !seen[id] {
					seen[id] = true
					results = append(results, jobInfo)
				}
				if debug {
					fmt.Fprintf(os.Stderr, "Added job: %s at %s (%s)\n", title, company, location)
				}
			})

			// A worldwide search repeats jobs from the United States at first.
			// A full search after the short ones starts with the jobs they found.
			if len(results) == before && search.Get("location") != worldwide && (short == 0 || i < short) {
				repeats++ // Other searches already found this page.
			} else {
				repeats = 0
			}
			if doc.Find("div.base-card").Length() > validCards {
				failed++
			} else {
				completed++
			}
			progress.Update(results)
		}
	}
	if failed > 0 {
		if completed == 0 && len(results) > 0 {
			completed = 1 // Some postings were readable even though no page was fully covered.
		}
		return results, &models.CoverageError{Completed: completed, Failed: failed}
	}
	return results, nil
}

// LinkedInOptions narrows a search. Without them it covers the United States.
type LinkedInOptions struct {
	International bool // Search worldwide as well.
	Days          int  // Only jobs posted in the last days; 0 for any time.
	// Recent, when set, reads every term for this many days only, and then a
	// quarter of the terms for Days. Turn picks the quarter. LinkedIn refuses too
	// many requests to read everything daily, and this way new jobs come first.
	Recent, Turn int
}

const linkedInTurns = 4

// linkedInSearches returns one query for each term and place, and how many of
// them are the short ones of options.Recent.
func linkedInSearches(description, city string, remoteOnly bool, options LinkedInOptions) (searches []url.Values, short int) {
	if options.Recent > 0 {
		recent := options
		recent.Recent, recent.Days = 0, options.Recent
		searches, _ = linkedInSearches(description, city, remoteOnly, recent)
		short = len(searches)
	}
	places := []string{"United States"}
	if city != "" {
		places = []string{city}
	} else if options.International {
		places = append(places, worldwide)
	}
	for i, term := range utils.SearchTerms(description) {
		if options.Recent > 0 && i%linkedInTurns != options.Turn%linkedInTurns {
			continue
		}
		for _, place := range places {
			search := url.Values{"keywords": {term}, "location": {place}, "position": {"1"}, "pageNum": {"0"}}
			if remoteOnly {
				search.Set("f_WT", "2") // 1 = On-site, 2 = Remote, 3 = Hybrid
				if city == "" && !strings.Contains(strings.ToLower(term), "remote") {
					search.Set("keywords", term+" remote")
				}
			}
			if options.Days > 0 {
				search.Set("f_TPR", fmt.Sprintf("r%d", options.Days*24*60*60))
			}
			searches = append(searches, search)
		}
	}
	return searches, short
}

func linkedInPause(proxyURL string) time.Duration {
	if client.Rotates(proxyURL) {
		return rotatingDelay
	}
	return minDelay + time.Duration(rand.Int63n(int64(maxDelay-minDelay)))
}

func fetchPageWithRetries(httpClient *http.Client, pageURL string, pause time.Duration, addReferrer, debug bool) (doc *goquery.Document, err error) {
	for try := 0; try < maxRetries; try++ {
		if try > 0 {
			sourceSleep(rateLimitDelay)
		} else {
			sourceSleep(pause)
		}
		if doc, err = fetchPage(httpClient, pageURL, addReferrer, debug); err == nil {
			return doc, nil
		}
	}
	return nil, err
}

// findSalaryInJobCard looks for salary information in various parts of the job card
func findSalaryInJobCard(s *goquery.Selection) string {
	// Check benefits section
	benefitsText := s.Find("div.job-posting-benefits").Text()
	if match := utils.FindSalaryInText(benefitsText); match != "" {
		return match
	}

	// Check metadata section
	metadataText := s.Find("div.base-search-card__metadata").Text()
	if match := utils.FindSalaryInText(metadataText); match != "" {
		return match
	}

	// Check description preview
	descText := s.Find("div.job-search-card__description").Text()
	if match := utils.FindSalaryInText(descText); match != "" {
		return match
	}

	return ""
}

// fetchPage fetches a single page with proper headers and referrer
func fetchPage(httpClient *http.Client, url string, addReferrer bool, debug bool) (*goquery.Document, error) {
	req, err := http.NewRequest("GET", url, nil)
	if err != nil {
		return nil, fmt.Errorf("failed to create request: %v", err)
	}

	// Use mobile headers
	referer := ""
	if addReferrer {
		referer = linkedinJobSearchURL
	}
	headers := getLinkedInHeaders(referer)
	for key, values := range headers {
		req.Header[key] = values
	}

	resp, err := httpClient.Do(req)
	if err != nil {
		return nil, fmt.Errorf("failed to fetch page: %v", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("received non-200 status code: %d", resp.StatusCode)
	}

	// Read and parse the response body
	body, err := client.ReadResponseBody(resp)
	if err != nil {
		return nil, fmt.Errorf("failed to read response body: %v", err)
	}

	if debug {
		fmt.Fprintf(os.Stderr, "Response body:\n%s\n", string(body))
	}

	// Create a new reader with the same content for goquery
	doc, err := goquery.NewDocumentFromReader(strings.NewReader(string(body)))
	if err != nil {
		return nil, fmt.Errorf("failed to parse HTML: %v", err)
	}

	if strings.TrimSpace(string(body)) != "" && doc.Find("div.base-card").Length() == 0 {
		return nil, fmt.Errorf("unrecognized search response; coverage unknown")
	}
	return doc, nil
}

// visitHomepage visits LinkedIn homepage to get initial cookies
func visitHomepage(httpClient *http.Client, debug bool) error {
	req, err := http.NewRequest("GET", linkedinBaseURL, nil)
	if err != nil {
		return fmt.Errorf("failed to create request: %v", err)
	}

	headers := client.GetRandomHeaders()
	for key, values := range headers {
		req.Header[key] = values
	}

	resp, err := httpClient.Do(req)
	if err != nil {
		return fmt.Errorf("failed to fetch homepage: %v", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("received non-200 status code from homepage: %d", resp.StatusCode)
	}

	// Read and parse the response body
	body, err := client.ReadResponseBody(resp)
	if err != nil {
		return fmt.Errorf("failed to read homepage body: %v", err)
	}

	if debug {
		fmt.Fprintf(os.Stderr, "Homepage response body:\n%s\n", string(body))
	}

	return nil
}
