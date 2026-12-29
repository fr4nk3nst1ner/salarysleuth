package scraper

import (
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"testing"

	"github.com/fr4nk3nst1ner/salarysleuth/internal/models"
)

// LinkedIn returns ten jobs from any starting point; none may be skipped.
func TestLinkedInReadsEveryJobOnce(t *testing.T) {
	const total = 47
	var places []string
	offlineSources(t, func(r *http.Request) (*http.Response, error) {
		q := r.URL.Query()
		start, _ := strconv.Atoi(q.Get("start"))
		if start == 0 {
			places = append(places, q.Get("keywords")+"@"+q.Get("location")+"/"+q.Get("f_TPR"))
		}
		var page strings.Builder
		for i := start; i < start+10 && i < total; i++ {
			fmt.Fprintf(&page, `<div class="base-card"><h3 class="base-search-card__title">Nurse</h3><h4 class="base-search-card__subtitle">C%d</h4><a class="base-card__full-link" href="https://www.linkedin.com/jobs/view/nurse-at-c-%d?position=%d&refId=x"></a></div>`, i, 1000000+i, i)
		}
		return fixtureResponse(200, page.String()), nil
	})
	jobs, err := ScrapeLinkedIn(`nurse|"night nurse"`, "", "", false, false, false, 20, false, "", &models.ScrapeProgress{}, LinkedInOptions{International: true, Days: 7})
	if err != nil || len(jobs) != total {
		t.Fatalf("read %d of %d jobs: %v", len(jobs), total, err)
	}
	if strings.Contains(jobs[0].URL, "?") {
		t.Fatalf("tracking kept: %s", jobs[0].URL)
	}
	if got := strings.Join(places, " "); got != `nurse@United States/r604800 nurse@Worldwide/r604800 "night nurse"@United States/r604800 "night nurse"@Worldwide/r604800` {
		t.Fatal(got)
	}
	places = nil
	ScrapeLinkedIn("nurse", "", "", false, false, false, 1, false, "", &models.ScrapeProgress{}, LinkedInOptions{})
	if len(places) != 1 || places[0] != "nurse@United States/" {
		t.Fatalf("default search: %v", places)
	}
}

func TestLinkedInPostedPay(t *testing.T) {
	refusals := 0
	offlineSources(t, func(r *http.Request) (*http.Response, error) {
		switch id := r.URL.Path[strings.LastIndex(r.URL.Path, "/")+1:]; id {
		case "1000001":
			if refusals++; refusals == 1 {
				return fixtureResponse(429, ""), nil
			}
			return fixtureResponse(200, `<div class="show-more-less-html__markup">Annual Salary <strong>$320,000</strong>—$405,000 USD</div>`), nil
		case "1000002":
			return fixtureResponse(200, `<div class="compensation__salary">$158,400.00/yr - $320,000.00/yr</div><div class="show-more-less-html__markup">Join us</div>`), nil
		case "1000003":
			return fixtureResponse(200, `<div class="show-more-less-html__markup"><p>No pay here</p><ul><li>4+ years of experience</li></ul></div>`), nil
		case "1000004":
			return fixtureResponse(200, `<html>please sign in</html>`), nil
		case "1000005":
			return fixtureResponse(404, ""), nil
		}
		return fixtureResponse(429, ""), nil
	})
	got := map[string]string{}
	link := func(id string) string { return "https://www.linkedin.com/jobs/view/red-team-" + id }
	err := LinkedInPostedPay([]string{link("1000001"), "https://evil.test/jobs/view/1000002", link("1000002"), link("1000003"), link("1000004"), link("1000005"), link("1000006"), link("1000002")}, "", func(l, pay string, details *models.JobDetails) {
		got[l] = pay
		if (details != nil && details.Years == 4) != (l == link("1000003")) {
			t.Errorf("%s: %+v", l, details)
		}
	})
	want := map[string]string{link("1000001"): "$320,000 - $405,000", link("1000002"): "$158,400 - $320,000", link("1000003"): "", link("1000005"): ""}
	if err != errLinkedInRefuses || fmt.Sprint(got) != fmt.Sprint(want) {
		t.Fatalf("%v\n got %v\nwant %v", err, got, want)
	}
}

// A board with many matches is read in one request, one job at a time.
func TestGreenhousePayFromOneLargePage(t *testing.T) {
	requests := 0
	offlineSources(t, func(r *http.Request) (*http.Response, error) {
		requests++
		return fixtureResponse(200, `{"meta":{"total":2},"jobs":[{"id":1,"content":"&lt;p&gt;$100,000 - $120,000&lt;/p&gt;"},{"id":"odd"},{"id":2,"content":"none"},{"id":99,"content":"$1"}]}`), nil
	})
	client, _ := sourceClient("")
	wanted := map[int64]bool{}
	for id := int64(1); id <= maxGreenhouseDetails+1; id++ {
		wanted[id] = true
	}
	pay := greenhousePay(client, "synthetic", wanted, false)
	if requests != 1 || pay[1].pay != "$100,000 - $120,000" || pay[2].pay != "" || len(pay) != 2 {
		t.Fatalf("%d requests, %v", requests, pay)
	}
}
