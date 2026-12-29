package scraper

import (
	"github.com/fr4nk3nst1ner/salarysleuth/internal/models"
	"net/http"
	"strings"
	"testing"
)

func TestPhase2RemovedBoardsNotScanned(t *testing.T) {
	for source, boards := range map[string][]string{"greenhouse": greenhouseCompanies, "lever": leverCompanies} {
		removed := "doordash notion canva snap square rippling hashicorp confluent snowflake dbt miro loom zapier monday clickup linear retool framer"
		if source == "lever" {
			removed = "secureframe threatconnect plaid color"
		}
		for _, board := range boards {
			for _, dead := range strings.Fields(removed) {
				if board == dead {
					t.Errorf("%s still scans missing board %s", source, board)
				}
			}
		}
	}
}

func TestPhase2RemovedBoardsRemainCoverageExclusions(t *testing.T) {
	oldGH, oldLever := greenhouseCompanies, leverCompanies
	greenhouseCompanies, leverCompanies = []string{"live"}, []string{"live"}
	t.Cleanup(func() { greenhouseCompanies, leverCompanies = oldGH, oldLever })
	offlineSources(t, func(r *http.Request) (*http.Response, error) {
		if !strings.Contains(r.URL.Path, "/live") {
			t.Fatalf("removed board requested: %s", r.URL.Path)
		}
		if strings.Contains(r.URL.Host, "greenhouse") {
			return fixtureResponse(200, `{"jobs":[]}`), nil
		}
		return fixtureResponse(200, "[]"), nil
	})
	for _, source := range []string{"greenhouse", "lever"} {
		progress := &models.ScrapeProgress{}
		var err error
		want := 13
		if source == "greenhouse" {
			_, err = ScrapeGreenhouse("synthetic", 1, false, "", progress, false)
		} else {
			want = 3
			_, err = ScrapeLever("synthetic", 1, false, "", progress, false)
		}
		if err != nil || len(progress.Warnings) != want {
			t.Fatalf("%s exclusions/status: %v %+v", source, err, progress.Warnings)
		}
		for _, warning := range progress.Warnings {
			if warning.Code != "board_removed" || warning.Board == "" || warning.Company == "" {
				t.Fatal("missing explicit removed-company identity")
			}
		}
	}
}
