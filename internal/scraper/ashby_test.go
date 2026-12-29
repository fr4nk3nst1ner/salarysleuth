package scraper

import (
	"errors"
	"net/http"
	"strings"
	"testing"

	"github.com/fr4nk3nst1ner/salarysleuth/internal/models"
	"github.com/fr4nk3nst1ner/salarysleuth/internal/utils"
)

func scrapeSyntheticAshby(t *testing.T, slugs []string, transport fixtureTransport) ([]models.SalaryInfo, *models.ScrapeProgress, error) {
	t.Helper()
	old := ashbyBoards
	t.Cleanup(func() { ashbyBoards = old })
	ashbyBoards = nil
	for _, slug := range slugs {
		ashbyBoards = append(ashbyBoards, ashbyBoard{slug, "Company " + slug})
	}
	offlineSources(t, transport)
	progress := &models.ScrapeProgress{}
	jobs, err := ScrapeAshby("security", 1, false, "", progress, false)
	return jobs, progress, err
}

func TestAshbyReadsJobsPayAndPlaces(t *testing.T) {
	const salary = `{"compensationType":"Salary","interval":"1 YEAR","currencyCode":`
	board := `{"apiVersion":"1","jobs":[
	{"title":"Security Engineer ","jobUrl":"https://x.test/usd","isListed":true,"location":"San Francisco","secondaryLocations":[{"location":"Toronto"},{"location":"San Francisco"}],"address":{"postalAddress":{"addressCountry":"United States"}},
	 "compensation":{"summaryComponents":[` + salary + `"CAD","minValue":250000,"maxValue":535000}],"compensationTiers":[{"components":[` + salary + `"USD","minValue":205000,"maxValue":380000},{"compensationType":"Bonus","interval":"1 YEAR","currencyCode":"USD","minValue":1,"maxValue":900000}]},{"components":[` + salary + `"USD","minValue":175000,"maxValue":325000}]}]}},
	{"title":"Security Lead","jobUrl":"https://x.test/abroad","location":"Nairobi Office HQ2","workplaceType":"Remote","address":{"postalAddress":{"addressCountry":"Rwanda"}},"compensation":{"summaryComponents":[` + salary + `"GBP","minValue":92000,"maxValue":126000}]}},
	{"title":"Security Intern","jobUrl":"https://x.test/hourly","location":"Dublin","address":{"postalAddress":{"addressCountry":"United States"}},"compensation":{"summaryComponents":[{"compensationType":"Salary","interval":"1 HOUR","currencyCode":"USD","minValue":40.5,"maxValue":60}]}},
	{"title":"Security Writer","jobUrl":"https://x.test/text","location":"Remote","descriptionPlain":"The base salary range is $150,000 - $190,000 per year.","compensation":{"summaryComponents":[]}},
	{"title":"Security Odd","jobUrl":"https://x.test/odd","location":7,"descriptionPlain":"Salary $150,000 - $190,000"},
	{"title":"Security Hidden","jobUrl":"https://x.test/hidden","isListed":false},
	{"title":"Cook","jobUrl":"https://x.test/cook","descriptionPlain":"security"}]}`
	jobs, _, err := scrapeSyntheticAshby(t, []string{"one"}, func(r *http.Request) (*http.Response, error) {
		if r.URL.Path != "/posting-api/job-board/one" || r.URL.RawQuery != "includeCompensation=true" {
			t.Errorf("unexpected request %s", r.URL)
		}
		return fixtureResponse(200, board), nil
	})
	if err != nil || len(jobs) != 5 {
		t.Fatalf("%v %+v", err, jobs)
	}
	for i, want := range []struct {
		title, place, pay string
		abroad            bool
	}{
		{"Security Engineer", "San Francisco; Toronto", "$175,000 - $380,000", false},
		{"Security Lead", "Nairobi Office HQ2; Remote", "£92,000 - £126,000", true},
		{"Security Intern", "Dublin, US", "$40.50 - $60/hr", false},
		{"Security Writer", "Remote", "$150,000 - $190,000", false},
		{"Security Odd", "", "Not Available", false},
	} {
		got := jobs[i]
		if got.Title != want.title || got.Location != want.place || got.SalaryRange != want.pay || utils.IsInternational(got.Location) != want.abroad || got.Company != "Company one" || got.Source != "ashby" {
			t.Errorf("got %+v, want %+v", got, want)
		}
	}
}

func TestAshbyCoverage(t *testing.T) {
	const good = `{"jobs":[{"title":"Security Engineer","jobUrl":"https://x.test/1"}]}`
	reply := func(r *http.Request) (*http.Response, error) {
		switch name := r.URL.Path[strings.LastIndex(r.URL.Path, "/")+1:]; {
		case strings.HasPrefix(name, "missing"):
			return fixtureResponse(404, ""), nil
		case name == "refused":
			return fixtureResponse(429, ""), nil
		case name == "down":
			return nil, errors.New("synthetic timeout")
		case name == "cut":
			return fixtureResponse(200, good[:len(good)-2]), nil
		case name == "other":
			return fixtureResponse(200, `{"error":"no"}`), nil
		case name == "page":
			return fixtureResponse(200, `<html>`), nil
		case name == "null":
			return fixtureResponse(200, `{"jobs":null}`), nil
		case name == "nameless":
			return fixtureResponse(200, `{"jobs":[{"title":"Security"}]}`), nil
		}
		return fixtureResponse(200, good), nil
	}
	for _, check := range []struct {
		boards, status string
		jobs, missing  int
	}{
		{"a b c d e f", "success", 6, 0}, {"a b missing1", "success", 2, 1}, {"a missing1 missing2", "partial", 1, 2}, {"missing1", "failed", 0, 1},
		{"a refused", "partial", 1, 0}, {"a down", "partial", 1, 0}, {"a cut", "partial", 2, 0}, {"a other", "partial", 1, 0},
		{"a page", "partial", 1, 0}, {"a null", "partial", 1, 0}, {"a nameless", "partial", 1, 0}, {"refused", "failed", 0, 0},
	} {
		jobs, progress, err := scrapeSyntheticAshby(t, strings.Fields(check.boards), reply)
		if models.SourceStatus(err) != check.status || len(jobs) != check.jobs || len(progress.Warnings) != check.missing {
			t.Errorf("%s: %s with %d jobs, %+v (%v)", check.boards, models.SourceStatus(err), len(jobs), progress.Warnings, err)
		}
	}
}

func TestAshbyBoardsAreListedOnce(t *testing.T) {
	seen := make(map[string]bool)
	for _, slug := range append(append([]string(nil), greenhouseCompanies...), leverCompanies...) {
		seen[slug] = true
	}
	for _, removed := range append(append([]string(nil), removedGreenhouseBoards...), removedLeverBoards...) {
		seen[removed] = true
	}
	for _, board := range ashbyBoards {
		if board.slug == "" || board.company == "" || seen[board.slug] {
			t.Errorf("%+v is incomplete or listed twice", board)
		}
		seen[board.slug] = true
	}
}
