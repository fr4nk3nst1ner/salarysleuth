package scraper

import (
	"github.com/fr4nk3nst1ner/salarysleuth/internal/models"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"
)

type fixtureTransport func(*http.Request) (*http.Response, error)

func (f fixtureTransport) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }
func fixtureResponse(code int, body string) *http.Response {
	return &http.Response{StatusCode: code, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(body))}
}

func offlineSources(t *testing.T, transport fixtureTransport) {
	previousClient, previousSleep := sourceClient, sourceSleep
	sourceClient = func(string) (*http.Client, error) { return &http.Client{Transport: transport}, nil }
	sourceSleep = func(time.Duration) {}
	t.Cleanup(func() { sourceClient = previousClient; sourceSleep = previousSleep })
}

func TestCompanyBoardPartialCoverage(t *testing.T) {
	for _, source := range []string{"greenhouse", "lever"} {
		t.Run(source, func(t *testing.T) {
			oldGreenhouse, oldLever := greenhouseCompanies, leverCompanies
			greenhouseCompanies = []string{"good", "bad"}
			leverCompanies = []string{"good", "bad"}
			t.Cleanup(func() { greenhouseCompanies = oldGreenhouse; leverCompanies = oldLever })
			offlineSources(t, func(r *http.Request) (*http.Response, error) {
				if strings.Contains(r.URL.Path, "bad") {
					return fixtureResponse(503, "offline"), nil
				}
				if source == "lever" {
					return fixtureResponse(200, `[{"id":"one","text":"Security Engineer","hostedUrl":"https://example.test/1"}]`), nil
				}
				if strings.HasSuffix(r.URL.Path, "jobs") {
					return fixtureResponse(200, `{"jobs":[{"id":1,"title":"Security Engineer","absolute_url":"https://example.test/1"}]}`), nil
				}
				return fixtureResponse(200, `{"id":1,"content":"synthetic"}`), nil
			})
			var jobs []models.SalaryInfo
			var err error
			if source == "lever" {
				jobs, err = ScrapeLever("Security", 1, false, "", &models.ScrapeProgress{}, false)
			} else {
				jobs, err = ScrapeGreenhouse("Security", 1, false, "", &models.ScrapeProgress{}, false)
			}
			if models.SourceStatus(err) != "partial" || len(jobs) != 1 {
				t.Fatalf("%s: jobs=%d status=%s", source, len(jobs), models.SourceStatus(err))
			}
		})
	}
}

func TestHTMLFailuresCannotBecomeEmptySuccess(t *testing.T) {
	offlineSources(t, func(r *http.Request) (*http.Response, error) {
		return fixtureResponse(200, "<html>unrecognized challenge or changed markup</html>"), nil
	})
	for _, source := range []string{"linkedin", "indeed", "monster"} {
		var jobs []models.SalaryInfo
		var err error
		switch source {
		case "linkedin":
			jobs, err = ScrapeLinkedIn("synthetic", "", "", false, false, false, 1, false, "", &models.ScrapeProgress{}, LinkedInOptions{})
		case "indeed":
			jobs, err = ScrapeIndeed("synthetic", 1, false, "", &models.ScrapeProgress{}, false)
		case "monster":
			jobs, err = ScrapeMonster("synthetic", 1, false, "", &models.ScrapeProgress{}, false)
		}
		if err == nil || len(jobs) != 0 {
			t.Fatalf("%s accepted unknown HTML as healthy empty results", source)
		}
	}
}

func TestLinkedInKeepsCompletedPage(t *testing.T) {
	offlineSources(t, func(r *http.Request) (*http.Response, error) {
		if r.URL.Query().Get("start") != "" {
			return fixtureResponse(503, "failed"), nil
		}
		return fixtureResponse(200, `<div class="base-card"><h3 class="base-search-card__title">Security Engineer</h3><h4 class="base-search-card__subtitle">Synthetic</h4><a class="base-card__full-link" href="https://example.test/1"></a></div>`), nil
	})
	jobs, err := ScrapeLinkedIn("synthetic", "", "", false, false, false, 2, false, "", &models.ScrapeProgress{}, LinkedInOptions{})
	if len(jobs) != 1 || models.SourceStatus(err) != "partial" {
		t.Fatal("completed page lost or failure hidden")
	}
}

func TestBoardSchemaChangeIsFailure(t *testing.T) {
	transport := fixtureTransport(func(r *http.Request) (*http.Response, error) { return fixtureResponse(200, "null"), nil })
	client := &http.Client{Transport: transport}
	if _, err := fetchLeverJobs(client, "synthetic", false); err == nil {
		t.Fatal("null postings accepted")
	}
	if _, err := fetchGreenhouseJobs(client, "synthetic", false); err == nil {
		t.Fatal("missing jobs accepted")
	}
}
