package scraper

import (
	"errors"
	"fmt"
	"net/http"
	"strings"
	"testing"

	"github.com/fr4nk3nst1ner/salarysleuth/internal/models"
)

func TestPhase1MissingBoardsAreSeparateFromRequestFailures(t *testing.T) {
	for _, source := range []string{"greenhouse", "lever"} {
		for _, scenario := range []struct {
			name                  string
			good, missing, failed int
			status                string
		}{
			{"some missing", 1, 1, 0, "success"},
			{"reported 18 of 45", 27, 18, 0, "success"},
			{"all missing", 0, 2, 0, "failed"},
			{"majority missing", 1, 2, 0, "partial"},
			{"missing and server failure", 1, 1, 1, "partial"},
		} {
			t.Run(source+"/"+scenario.name, func(t *testing.T) {
				previousGreenhouse, previousLever := greenhouseCompanies, leverCompanies
				var companies []string
				for _, group := range []struct {
					prefix string
					count  int
				}{{"good", scenario.good}, {"missing", scenario.missing}, {"failed", scenario.failed}} {
					for n := 0; n < group.count; n++ {
						companies = append(companies, fmt.Sprintf("%s%d", group.prefix, n))
					}
				}
				greenhouseCompanies, leverCompanies = companies, companies
				t.Cleanup(func() { greenhouseCompanies, leverCompanies = previousGreenhouse, previousLever })
				offlineSources(t, func(r *http.Request) (*http.Response, error) {
					if strings.Contains(r.URL.Path, "missing") {
						return fixtureResponse(404, "board missing"), nil
					}
					if strings.Contains(r.URL.Path, "failed") {
						return fixtureResponse(503, "unavailable"), nil
					}
					if source == "lever" {
						return fixtureResponse(200, `[{"id":"one","text":"Security Engineer","hostedUrl":"https://example.invalid/one"}]`), nil
					}
					if strings.HasSuffix(r.URL.Path, "/jobs") {
						return fixtureResponse(200, `{"jobs":[{"id":1,"title":"Security Engineer","absolute_url":"https://example.invalid/one"}]}`), nil
					}
					return fixtureResponse(200, `{"content":"synthetic"}`), nil
				})
				progress := &models.ScrapeProgress{}
				var jobs []models.SalaryInfo
				var err error
				if source == "greenhouse" {
					jobs, err = ScrapeGreenhouse("Security", 1, false, "", progress, false)
				} else {
					jobs, err = ScrapeLever("Security", 1, false, "", progress, false)
				}
				if models.SourceStatus(err) != scenario.status || len(jobs) != scenario.good {
					t.Fatalf("jobs=%d status=%s; want jobs=%d status=%s", len(jobs), models.SourceStatus(err), scenario.good, scenario.status)
				}
				var missingWarnings []models.SourceWarning
				for _, warning := range progress.Warnings {
					if warning.Code == "board_not_found" {
						missingWarnings = append(missingWarnings, warning)
					}
				}
				if len(missingWarnings) != scenario.missing {
					t.Fatalf("missing board warnings: %+v", progress.Warnings)
				}
				named := make(map[string]bool) // Boards are read at the same time, so in any order.
				for _, warning := range missingWarnings {
					if warning.Company != "" {
						named[warning.Board] = true
					}
				}
				for n := range scenario.missing {
					if !named[fmt.Sprintf("missing%d", n)] {
						t.Fatalf("missing%d not reported: %+v", n, missingWarnings)
					}
				}
			})
		}
	}
}

func TestPhase1OnlyBoard404IsAConfigurationWarning(t *testing.T) {
	for _, source := range []string{"greenhouse", "lever"} {
		for _, scenario := range []string{"timeout", "rate-limit", "server-error", "blocked", "unreadable"} {
			t.Run(source+"/"+scenario, func(t *testing.T) {
				oldGreenhouse, oldLever := greenhouseCompanies, leverCompanies
				greenhouseCompanies, leverCompanies = []string{"synthetic"}, []string{"synthetic"}
				t.Cleanup(func() { greenhouseCompanies, leverCompanies = oldGreenhouse, oldLever })
				offlineSources(t, func(*http.Request) (*http.Response, error) {
					switch scenario {
					case "timeout":
						return nil, errors.New("synthetic timeout")
					case "rate-limit":
						return fixtureResponse(429, "rate limited"), nil
					case "server-error":
						return fixtureResponse(503, "unavailable"), nil
					case "blocked":
						return fixtureResponse(403, "blocked"), nil
					default:
						return fixtureResponse(200, "unreadable"), nil
					}
				})
				progress := &models.ScrapeProgress{}
				var err error
				if source == "greenhouse" {
					_, err = ScrapeGreenhouse("Security", 1, false, "", progress, false)
				} else {
					_, err = ScrapeLever("Security", 1, false, "", progress, false)
				}
				missing := 0
				for _, warning := range progress.Warnings {
					if warning.Code == "board_not_found" {
						missing++
					}
				}
				if models.SourceStatus(err) != "failed" || missing != 0 {
					t.Fatalf("real failure converted to missing-board warning: %v %+v", err, progress.Warnings)
				}
			})
		}
	}
}
