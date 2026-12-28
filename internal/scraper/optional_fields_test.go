package scraper

import (
	"fmt"
	"net/http"
	"strings"
	"testing"

	"github.com/fr4nk3nst1ner/salarysleuth/internal/models"
)

func TestLeverDecimalSalaryAmounts(t *testing.T) {
	for _, test := range []struct{ name, salary, want string }{
		{"hourly cents", `{"min":34.15,"max":45.5,"currency":"USD","interval":"hour"}`, "$34.15 - $45.50/hour"},
		{"whole dollars", `{"min":100000,"max":150000,"currency":"USD"}`, "$100,000 - $150,000/year"},
		{"default currency", `{"min":34.15,"max":34.15,"interval":"hour"}`, "$34.15/hour"},
		{"whole decimal", `{"max":100000.0}`, "$100,000/year"},
		{"stated currency", `{"min":34.15,"max":45.5,"currency":"EUR","interval":"hour"}`, "EUR 34.15 - EUR 45.50/hour"},
		{"other dollar currency", `{"max":125000,"currency":"CAD"}`, "CAD 125,000/year"},
	} {
		t.Run(test.name, func(t *testing.T) {
			body := `[{"id":"one","text":"Security Engineer","hostedUrl":"https://example.test/one","salaryRange":` + test.salary + `}]`
			client := &http.Client{Transport: fixtureTransport(func(*http.Request) (*http.Response, error) {
				return fixtureResponse(http.StatusOK, body), nil
			})}
			jobs, err := fetchLeverJobs(client, "synthetic", false)
			if err != nil || len(jobs) != 1 {
				t.Fatalf("decimal salary discarded readable posting: jobs=%d err=%v", len(jobs), err)
			}
			if got := extractLeverSalary(jobs[0], false); got != test.want {
				t.Fatalf("salary=%q, want %q", got, test.want)
			}
		})
	}
}

func scrapePostingFixture(t *testing.T, source, body string) ([]models.SalaryInfo, error) {
	t.Helper()
	oldGreenhouse, oldLever := greenhouseCompanies, leverCompanies
	greenhouseCompanies, leverCompanies = []string{"synthetic"}, []string{"synthetic"}
	t.Cleanup(func() { greenhouseCompanies, leverCompanies = oldGreenhouse, oldLever })
	offlineSources(t, func(r *http.Request) (*http.Response, error) {
		if source == "greenhouse" && strings.Contains(r.URL.Path, "/jobs/") {
			return fixtureResponse(http.StatusOK, `{"content":"Annual salary $100,000 - $120,000"}`), nil
		}
		return fixtureResponse(http.StatusOK, body), nil
	})
	if source == "lever" {
		return ScrapeLever("Security", 1, false, "", &models.ScrapeProgress{}, false)
	}
	return ScrapeGreenhouse("Security", 1, false, "", &models.ScrapeProgress{}, false)
}

func TestOptionalPostingFieldsKeepBoardCoverage(t *testing.T) {
	for _, source := range []string{"lever", "greenhouse"} {
		fields := []string{
			`"salaryRange":"unexpected"`,
			`"salaryRange":{"min":"unknown","max":50}`,
			`"categories":{"location":17}`,
			`"lists":[{"content":false}]`,
			`"descriptionPlain":[]`,
			`"createdAt":{}`,
			`"applyUrl":17`,
		}
		if source == "greenhouse" {
			fields = []string{`"location":{"name":17}`, `"metadata":[{"id":"unexpected"}]`, `"content":{}`, `"metadata":"unexpected"`}
		}
		for _, field := range fields {
			t.Run(source+"/"+field, func(t *testing.T) {
				var body string
				if source == "lever" {
					body = fmt.Sprintf(`[{"id":"one","text":"Security Engineer","hostedUrl":"https://example.test/one"},{"id":"two","text":"Security Engineer","hostedUrl":"https://example.test/two",%s},{"id":"three","text":"Security Engineer","hostedUrl":"https://example.test/three"}]`, field)
				} else {
					body = fmt.Sprintf(`{"jobs":[{"id":1,"title":"Security Engineer","absolute_url":"https://example.test/one"},{"id":2,"title":"Security Engineer","absolute_url":"https://example.test/two",%s},{"id":3,"title":"Security Engineer","absolute_url":"https://example.test/three"}]}`, field)
				}
				jobs, err := scrapePostingFixture(t, source, body)
				if err != nil || models.SourceStatus(err) != "success" || len(jobs) != 3 {
					t.Fatalf("optional field lost board coverage: jobs=%d status=%s err=%v", len(jobs), models.SourceStatus(err), err)
				}
				for n, job := range jobs {
					wantURL := []string{"https://example.test/one", "https://example.test/two", "https://example.test/three"}[n]
					if job.Title != "Security Engineer" || job.URL != wantURL || job.Source != source {
						t.Fatalf("readable identity lost: %+v", job)
					}
				}
				if jobs[1].SalaryRange != "Not Available" {
					t.Fatalf("unexpected optional fields should leave salary unknown: %+v", jobs[1])
				}
			})
		}
	}
}

func TestLeverBadOptionalFieldKeepsReadableSearchText(t *testing.T) {
	for _, fields := range []string{
		`"descriptionPlain":"Security operations","salaryRange":"unexpected"`,
		`"salaryRange":"unexpected","descriptionPlain":"Security operations"`,
	} {
		t.Run(fields, func(t *testing.T) {
			body := `[{"id":"one","text":"Software Engineer","hostedUrl":"https://example.test/one",` + fields + `}]`
			jobs, err := scrapePostingFixture(t, "lever", body)
			if err != nil || len(jobs) != 1 || jobs[0].SalaryRange != "Not Available" {
				t.Fatalf("malformed optional field hid readable description match: jobs=%+v err=%v", jobs, err)
			}
		})
	}
}

func TestUnreadablePostingDoesNotDiscardReadableNeighbors(t *testing.T) {
	for _, source := range []string{"lever", "greenhouse"} {
		good := `{"id":"one","text":"Security Engineer","hostedUrl":"https://example.test/one"}`
		bad := []string{`null`, `17`, `{"id":17,"text":"Security Engineer","hostedUrl":"https://example.test/bad"}`, `{"id":"two","text":{},"hostedUrl":"https://example.test/bad"}`, `{"id":"two","text":"Security Engineer","hostedUrl":false}`, `{"id":"two","text":" ","hostedUrl":"https://example.test/bad"}`}
		if source == "greenhouse" {
			good = `{"id":1,"title":"Security Engineer","absolute_url":"https://example.test/one"}`
			bad = []string{`null`, `17`, `{"id":"two","title":"Security Engineer","absolute_url":"https://example.test/bad"}`, `{"id":2,"title":{},"absolute_url":"https://example.test/bad"}`, `{"id":2,"title":"Security Engineer","absolute_url":false}`, `{"id":2,"title":" ","absolute_url":"https://example.test/bad"}`}
		}
		for n, posting := range bad {
			for _, mixed := range []bool{true, false} {
				t.Run(fmt.Sprintf("%s/%d/mixed=%t", source, n, mixed), func(t *testing.T) {
					body, count, wantStatus := "["+posting+"]", 0, "failed"
					if mixed {
						body, count, wantStatus = "["+good+","+posting+"]", 1, "partial"
					}
					if source == "greenhouse" {
						body = `{"jobs":` + body + `}`
					}
					jobs, err := scrapePostingFixture(t, source, body)
					if len(jobs) != count || models.SourceStatus(err) != wantStatus {
						t.Fatalf("required-field failure hidden or readable job discarded: jobs=%d status=%s err=%v", len(jobs), models.SourceStatus(err), err)
					}
				})
			}
		}
	}
}
