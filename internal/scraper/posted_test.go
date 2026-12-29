package scraper

import (
	"net/http"
	"strings"
	"testing"

	"github.com/fr4nk3nst1ner/salarysleuth/internal/models"
)

func TestSourcesGiveThePostingDate(t *testing.T) {
	offlineSources(t, func(r *http.Request) (*http.Response, error) {
		switch host := r.URL.Host; {
		case strings.Contains(host, "greenhouse"):
			return fixtureResponse(200, `{"jobs":[{"id":1,"title":"Nurse","absolute_url":"https://g.test/1","first_published":"2026-03-04T10:00:00-05:00"}]}`), nil
		case strings.Contains(host, "lever"):
			return fixtureResponse(200, `[{"id":"1","text":"Nurse","hostedUrl":"https://l.test/1","createdAt":1772636400000}]`), nil
		case strings.Contains(host, "ashby"):
			return fixtureResponse(200, `{"jobs":[{"title":"Nurse","jobUrl":"https://a.test/1","publishedAt":"2026-03-04T15:00:00.000+00:00"}]}`), nil
		}
		if r.URL.Query().Get("start") != "" {
			return fixtureResponse(200, ""), nil
		}
		return fixtureResponse(200, `<div class="base-card"><a class="base-card__full-link" href="https://www.linkedin.com/jobs/view/nurse-1000001"></a><h3 class="base-search-card__title">Nurse</h3><h4 class="base-search-card__subtitle">Acme</h4><time datetime="2026-03-04"></time></div>`), nil
	})
	for name, scrape := range map[string]func(*models.ScrapeProgress) ([]models.SalaryInfo, error){
		"greenhouse": func(p *models.ScrapeProgress) ([]models.SalaryInfo, error) {
			return ScrapeGreenhouse("nurse", 1, false, "", p, false)
		},
		"lever": func(p *models.ScrapeProgress) ([]models.SalaryInfo, error) {
			return ScrapeLever("nurse", 1, false, "", p, false)
		},
		"ashby": func(p *models.ScrapeProgress) ([]models.SalaryInfo, error) {
			return ScrapeAshby("nurse", 1, false, "", p, false)
		},
		"linkedin": func(p *models.ScrapeProgress) ([]models.SalaryInfo, error) {
			return ScrapeLinkedIn("nurse", "", "", false, false, false, 1, false, "", p, LinkedInOptions{})
		},
	} {
		jobs, err := scrape(&models.ScrapeProgress{})
		if len(jobs) == 0 || jobs[0].Posted != "2026-03-04" {
			t.Errorf("%s: %v %+v", name, err, jobs)
		}
	}
}
