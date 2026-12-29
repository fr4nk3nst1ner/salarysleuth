package main

import (
	"errors"
	"github.com/fr4nk3nst1ner/salarysleuth/internal/models"
	"github.com/fr4nk3nst1ner/salarysleuth/internal/scraper"
	"strings"
	"testing"
)

func TestPhase2AllSourceFilters(t *testing.T) {
	oldGH, oldLever, oldAshby, oldMonster, oldIndeed, oldLinkedIn := scrapeGreenhouse, scrapeLever, scrapeAshby, scrapeMonster, scrapeIndeed, scrapeLinkedIn
	t.Cleanup(func() {
		scrapeGreenhouse, scrapeLever, scrapeAshby, scrapeMonster, scrapeIndeed, scrapeLinkedIn = oldGH, oldLever, oldAshby, oldMonster, oldIndeed, oldLinkedIn
	})
	fixture := []models.SalaryInfo{{Title: "Security Intern", Location: "Office"}, {Title: "Security Engineer", Location: "Remote"}, {Title: "Finance Intern", Location: "Remote"}}
	for _, partial := range []bool{false, true} {
		stub := func(_ string, _ int, _ bool, _ string, p *models.ScrapeProgress, _ bool) ([]models.SalaryInfo, error) {
			p.Update(fixture)
			if partial {
				return fixture, errors.New("synthetic partial")
			}
			return fixture, nil
		}
		scrapeGreenhouse, scrapeLever, scrapeAshby, scrapeMonster, scrapeIndeed = stub, stub, stub, stub, stub
		scrapeLinkedIn = func(_ string, _ string, _ string, _ bool, _ bool, _ bool, _ int, _ bool, _ string, p *models.ScrapeProgress, _ scraper.LinkedInOptions) ([]models.SalaryInfo, error) {
			return stub("", 1, false, "", p, false)
		}
		for _, source := range []string{"linkedin", "greenhouse", "lever", "ashby", "monster", "indeed"} {
			var streamed []models.SalaryInfo
			progress := &models.ScrapeProgress{OnResults: func(jobs []models.SalaryInfo) { streamed = jobs }}
			jobs, err := searchSource(source, searchOptions{title: "Security", internships: true}, progress)
			if (err != nil) != partial || len(jobs) != 1 || jobs[0].Title != "Security Intern" {
				t.Fatalf("%s partial=%v: final filters ignored: %+v %v", source, partial, jobs, err)
			}
			if len(streamed) != 1 || streamed[0].Title != "Security Intern" {
				t.Fatalf("%s: partial stream bypassed filters", source)
			}
		}
	}
}

func TestPhase2UnsupportedCityFailsBeforeSearch(t *testing.T) {
	old := scrapeLever
	t.Cleanup(func() { scrapeLever = old })
	called := false
	scrapeLever = func(_ string, _ int, _ bool, _ string, _ *models.ScrapeProgress, _ bool) ([]models.SalaryInfo, error) {
		called = true
		return nil, nil
	}
	_, err := searchSource("lever", searchOptions{city: "Paris"}, &models.ScrapeProgress{})
	if err == nil || !strings.Contains(err.Error(), "-city") || called {
		t.Fatal("unsupported city silently ignored or made requests")
	}
}

func TestJobsOverTheLimitMakeASearchIncomplete(t *testing.T) {
	old := scrapeLever
	t.Cleanup(func() { scrapeLever = old })
	scrapeLever = func(_ string, _ int, _ bool, _ string, _ *models.ScrapeProgress, _ bool) ([]models.SalaryInfo, error) {
		return []models.SalaryInfo{{Title: "Security Intern 1", Location: "Remote"}, {Title: "Security Intern 2", Location: "Remote"}, {Title: "Security Intern 3", Location: "Remote"}}, nil
	}
	for limit, want := range map[int]string{2: "partial", 3: "success", 0: "success"} {
		jobs, err := searchSource("lever", searchOptions{title: "Security", internships: true, maxJobs: limit}, &models.ScrapeProgress{})
		if models.SourceStatus(err) != want || (limit > 0 && len(jobs) != limit) {
			t.Errorf("limit %d: %d jobs, %v", limit, len(jobs), err)
		}
	}
}
