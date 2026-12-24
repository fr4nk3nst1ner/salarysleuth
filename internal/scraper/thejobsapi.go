package scraper

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/fr4nk3nst1ner/salarysleuth/internal/models"
	"github.com/fr4nk3nst1ner/salarysleuth/internal/utils"
)

type advertisedPay struct {
	Min, Max         float64
	Currency, Period string
}

func (p advertisedPay) String() string {
	if p.Currency == "" || p.Period == "" || (p.Min <= 0 && p.Max <= 0) {
		return "Not Available"
	}
	suffix := " " + p.Currency + "/" + strings.ToLower(p.Period)
	min := strconv.FormatFloat(p.Min, 'f', -1, 64)
	max := strconv.FormatFloat(p.Max, 'f', -1, 64)
	switch {
	case p.Min <= 0:
		return "up to " + max + suffix
	case p.Max <= 0:
		return "from " + min + suffix
	case p.Min == p.Max:
		return min + suffix
	default:
		return min + " - " + max + suffix
	}
}

type jobsPage struct {
	Jobs []struct {
		Title, Organization, URL string
		Locations                []struct{ Label string }
		Salary                   advertisedPay
	}
	NextCursor string `json:"next_cursor"`
	Sample     struct{ Size int }
}

// SearchTheJobsAPI searches US postings only. The demo accepts a title,
// while an account search can search descriptions as well.
func SearchTheJobsAPI(source, description, city, title string, remote, internships, topPay bool, pages int) ([]models.SalaryInfo, error) {
	path := "/v1/demo/jobs"
	params := url.Values{"limit": {"25"}, "title": {description}}
	var key string
	if source == "thejobsapi" {
		key = strings.TrimSpace(os.Getenv("THEJOBSAPI_KEY"))
		if key == "" {
			return nil, fmt.Errorf("set THEJOBSAPI_KEY or use -source thejobsapi-demo")
		}
		path = "/v1/jobs"
		params = url.Values{"limit": {"25"}, "q": {description}, "country": {"US"}}
		if title != "" {
			params.Set("title", title)
		}
	}
	if city != "" && !strings.EqualFold(city, "United States") {
		params.Set("city", city)
	}
	if remote {
		params.Set("remote", "true")
	}

	client := &http.Client{Timeout: 20 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	var results []models.SalaryInfo
	for i := 0; i < pages; i++ {
		req, err := http.NewRequest(http.MethodGet, "https://api.thejobsapi.com"+path+"?"+params.Encode(), nil)
		if err != nil {
			return nil, err
		}
		if key != "" {
			req.Header.Set("Authorization", "Bearer "+key)
		}
		page, err := fetchJobsPage(client, req)
		if err != nil {
			return nil, err
		}
		if i == 0 && page.Sample.Size > 0 {
			fmt.Printf("Searching a sample of %d US jobs\n", page.Sample.Size)
		}
		for _, j := range page.Jobs {
			if j.Title == "" || j.Organization == "" || !strings.HasPrefix(j.URL, "https://") {
				continue
			}
			var labels []string
			for _, loc := range j.Locations {
				if loc.Label != "" {
					labels = append(labels, loc.Label)
				}
			}
			location := strings.Join(labels, " / ")
			// The API already applied the remote filter, independent of the location label.
			if !utils.IsValidJob(j.Title, location, title, false, internships, topPay, j.Organization) {
				continue
			}
			results = append(results, models.SalaryInfo{Company: j.Organization, Title: j.Title, Location: location, URL: j.URL, SalaryRange: j.Salary.String(), Source: source})
		}
		if page.NextCursor == "" || page.NextCursor == params.Get("cursor") {
			break
		}
		params.Set("cursor", page.NextCursor)
	}
	return results, nil
}

func fetchJobsPage(client *http.Client, req *http.Request) (jobsPage, error) {
	var page jobsPage
	resp, err := client.Do(req)
	if err != nil {
		return page, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return page, fmt.Errorf("The Jobs API returned %s", resp.Status)
	}
	if err := json.NewDecoder(resp.Body).Decode(&page); err != nil {
		return page, err
	}
	if page.Jobs == nil {
		return page, fmt.Errorf("missing jobs array")
	}
	return page, nil
}
