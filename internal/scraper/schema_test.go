package scraper

import (
	"fmt"
	"github.com/fr4nk3nst1ner/salarysleuth/internal/models"
	"net/http"
	"strings"
	"testing"
)

func TestReviewPhase1UnrecognizedBoardRecordsAreNotComplete(t *testing.T) {
	for _, source := range []string{"greenhouse", "lever"} {
		t.Run(source, func(t *testing.T) {
			previousGreenhouse, previousLever := greenhouseCompanies, leverCompanies
			greenhouseCompanies = []string{"synthetic"}
			leverCompanies = []string{"synthetic"}
			t.Cleanup(func() { greenhouseCompanies = previousGreenhouse; leverCompanies = previousLever })
			offlineSources(t, func(*http.Request) (*http.Response, error) {
				body := `[{"renamed_title":"Security Engineer","renamed_url":"https://example.invalid/old"}]`
				if source == "greenhouse" {
					body = `{"jobs":` + body + `}`
				}
				return fixtureResponse(200, body), nil
			})
			var jobs []models.SalaryInfo
			var err error
			if source == "greenhouse" {
				jobs, err = ScrapeGreenhouse("Security", 1, false, "", &models.ScrapeProgress{}, false)
			} else {
				jobs, err = ScrapeLever("Security", 1, false, "", &models.ScrapeProgress{}, false)
			}
			if err == nil {
				t.Fatalf("unrecognized nonempty posting records reported success with %d jobs; this would authorize source retirement", len(jobs))
			}
		})
	}
}

func TestReviewPhase1MixedLinkedInCardsArePartial(t *testing.T) {
	offlineSources(t, func(*http.Request) (*http.Response, error) {
		return fixtureResponse(200, `<div class="base-card"><h3 class="base-search-card__title">Security Engineer</h3><h4 class="base-search-card__subtitle">Synthetic</h4><a class="base-card__full-link" href="https://example.invalid/one"></a></div><div class="base-card"><span class="new-title">Security Engineer</span><span class="new-company">Synthetic</span></div>`), nil
	})
	jobs, err := ScrapeLinkedIn("Security", "", "", false, false, false, 1, false, "", &models.ScrapeProgress{}, LinkedInOptions{})
	if err == nil || len(jobs) != 1 {
		t.Fatalf("mixed readable/unreadable cards: jobs=%d status=%s; expected preserved job and incomplete coverage", len(jobs), models.SourceStatus(err))
	}
}

func TestPhase1BoardRecordsDistinguishFilteringAndPartialCoverage(t *testing.T) {
	for _, source := range []string{"greenhouse", "lever"} {
		for _, scenario := range []string{"empty", "filtered", "mixed"} {
			t.Run(source+"/"+scenario, func(t *testing.T) {
				oldGreenhouse, oldLever := greenhouseCompanies, leverCompanies
				greenhouseCompanies, leverCompanies = []string{"synthetic"}, []string{"synthetic"}
				t.Cleanup(func() { greenhouseCompanies, leverCompanies = oldGreenhouse, oldLever })
				offlineSources(t, func(r *http.Request) (*http.Response, error) {
					if source == "greenhouse" && !strings.HasSuffix(r.URL.Path, "/jobs") {
						return fixtureResponse(200, `{"content":"synthetic"}`), nil
					}
					title := "Security Engineer"
					if scenario == "filtered" {
						title = "Accountant"
					}
					record := fmt.Sprintf(`{"id":"one","text":%q,"hostedUrl":"https://example.invalid/one"}`, title)
					if source == "greenhouse" {
						record = fmt.Sprintf(`{"id":1,"title":%q,"absolute_url":"https://example.invalid/one"}`, title)
					}
					body := "[]"
					if scenario != "empty" {
						body = "[" + record
						if scenario == "mixed" {
							body += `,{"renamed_title":"unreadable"}`
						}
						body += "]"
					}
					if source == "greenhouse" {
						body = `{"jobs":` + body + `}`
					}
					return fixtureResponse(200, body), nil
				})
				var jobs []models.SalaryInfo
				var err error
				if source == "greenhouse" {
					jobs, err = ScrapeGreenhouse("Security", 1, false, "", &models.ScrapeProgress{}, false)
				} else {
					jobs, err = ScrapeLever("Security", 1, false, "", &models.ScrapeProgress{}, false)
				}
				if scenario == "mixed" {
					if models.SourceStatus(err) != "partial" || len(jobs) != 1 {
						t.Fatalf("readable job or incomplete coverage lost: jobs=%d err=%v", len(jobs), err)
					}
				} else if err != nil || len(jobs) != 0 {
					t.Fatalf("healthy empty/filtered response rejected: jobs=%d err=%v", len(jobs), err)
				}
			})
		}
	}
}

func TestPhase1OtherHTMLSourcesKeepMixedCards(t *testing.T) {
	for _, source := range []string{"indeed", "monster"} {
		t.Run(source, func(t *testing.T) {
			body := `<div class="job_seen_beacon" data-jk="one"><h2 class="jobTitle">Security Engineer</h2><span class="companyName">Synthetic</span></div><div class="job_seen_beacon"><span>unreadable</span></div>`
			if source == "monster" {
				body = `<div class="results-card"><h2 class="title"><a href="/one">Security Engineer</a></h2><span class="company-name">Synthetic</span></div><div class="results-card"><span>unreadable</span></div>`
			}
			offlineSources(t, func(*http.Request) (*http.Response, error) { return fixtureResponse(200, body), nil })
			var jobs []models.SalaryInfo
			var err error
			if source == "indeed" {
				jobs, err = ScrapeIndeed("Security", 1, false, "", &models.ScrapeProgress{}, false)
			} else {
				jobs, err = ScrapeMonster("Security", 1, false, "", &models.ScrapeProgress{}, false)
			}
			if len(jobs) != 1 || models.SourceStatus(err) != "partial" {
				t.Fatalf("%s: jobs=%d err=%v", source, len(jobs), err)
			}
		})
	}
}
