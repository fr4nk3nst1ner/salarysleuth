package main

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"
)

func publicSiteFixture(t *testing.T) {
	t.Helper()
	publicFixture(t)
	t.Setenv("WEB_SITE_URL", "https://jobs.example.com")
	old, oldUsage := publicPages.Load(), siteUsage.pending
	siteUsage.pending = usageTotals{}
	t.Cleanup(func() { publicPages.Store(old); siteUsage.pending = oldUsage })
	today := time.Now().Format(time.DateOnly)
	job := func(id, company, title, place, pay, source string) Job {
		return Job{ID: id, Company: company, Title: title, Location: place, SalaryRange: pay, Source: source, Posted: today,
			URL: "https://boards.example/" + id, LastSeen: time.Now(), FirstSeen: time.Now()}
	}
	var software []Job
	for company := range 8 {
		for role := range 3 {
			id := fmt.Sprintf("s%d-%d", company, role)
			software = append(software, job(id, fmt.Sprintf("Maker %d", company), fmt.Sprintf("Software Engineer, Team %d", role), "Austin, TX", "$150,000 - $200,000", "greenhouse"))
		}
	}
	for role := range 6 {
		software = append(software, job(fmt.Sprintf("a%d", role), "Acme, Inc.", fmt.Sprintf("Software Engineer %c", 'A'+role), "Denver, CO", "$150,000 - $200,000", "lever"))
	}
	hostile := job("evil", `<script>alert(1)</script>`, `"><img src=x onerror=alert(2)>`, `<b>x</b>`, "$150,000 - $200,000", "ashby")
	hostile.URL = "javascript:alert(3)"
	abroad := job("abroad", "Acme, Inc.", "Software Engineer Abroad", "Berlin", "", "lever")
	abroad.International = true
	software = append(software, hostile, abroad,
		job("a0-again", "Acme", "Software Engineer A", "Boulder, CO", "$150,000 - $200,000", "lever"),
		job("pay-ca", "Two Pays", "Software Engineer", "Palo Alto, CA", "$190,000 - $210,000", "ashby"),
		job("pay-tx", "Two Pays", "Software Engineer", "Austin, TX", "$140,000 - $160,000", "ashby"),
		job("nowhere", "Far Away", "Software Engineer", "Gift City", "", "ashby"),
		job("spread", "Two Pays", "Software Engineer, Distributed Systems", "Austin, TX", "$140,000 - $160,000", "ashby"),
		job("li", "Linked Only", "Software Engineer", "Austin, TX", "$1,000,000 - $2,000,000", "linkedin"))
	if err := readyLists[0].save(JobStore{LastUpdated: time.Now(), Jobs: software}); err != nil {
		t.Fatal(err)
	}
	if err := saveJobStore(JobStore{LastUpdated: time.Now(), Jobs: []Job{job("m1", "Acme", "Penetration Tester", "Remote", "", "greenhouse")}}); err != nil {
		t.Fatal(err)
	}
	site, err := buildPublicSite(time.Now())
	if err != nil {
		t.Fatal(err)
	}
	publicPages.Store(site)
}

func openPublic(path string, headers ...string) *httptest.ResponseRecorder {
	r := httptest.NewRequest(http.MethodGet, path, nil)
	r.Host = "jobs.example.com"
	for i := 0; i < len(headers); i += 2 {
		r.Header.Set(headers[i], headers[i+1])
	}
	w := httptest.NewRecorder()
	handlePublicPage(w, r)
	return w
}

func TestPublicPages(t *testing.T) {
	publicSiteFixture(t)
	page := openPublic("/company/acme").Body.String()
	for _, want := range []string{
		"7 open roles on Acme", "<dt>post pay</dt><dd>85%</dd>", "From 6 roles.", "$150k to $200k", "Denver, CO and 1 other place",
		`<link rel="canonical" href="https://jobs.example.com/company/acme">`, `href="/#list=software&amp;q=Acme`,
	} {
		if !strings.Contains(page, want) {
			t.Errorf("company page lacks %q", want)
		}
	}
	if strings.Contains(page, "noindex") || strings.Contains(page, "Abroad") || strings.Contains(page, "In the last 30 days, ") {
		t.Error("company page is hidden, lists a job abroad, or has a trend without a history")
	}
	if two := openPublic("/company/two-pays").Body.String(); !strings.Contains(two, "3 open roles") || strings.Contains(two, "remote") {
		t.Error("the same title with other pay is another role, and distributed systems aren't remote work")
	}
	if texas := openPublic("/pay/software-engineer/texas").Body.String(); strings.Contains(texas, "$190,000") || !strings.Contains(texas, "$140,000 - $160,000") {
		t.Error("a state shows pay from another state")
	}
	if small := openPublic("/company/maker-1").Body.String(); !strings.Contains(small, "noindex") || !strings.Contains(small, "3 open roles") {
		t.Error("a company with few roles must have an unindexed page")
	}
	for path, want := range map[string]int{"/company/nobody": 404, "/company/far-away": 404, "/companies/x": 404, "/company/linked-only": 404, "/pay/astronaut": 404, "/pay/astronaut/texas": 404,
		"/company/acme/": 301, "/pay/software-engineer": 200, "/pay/software-engineer/texas": 200, "/pay/software-engineer/ohio": 302, "/pay/software-engineer/nowhere": 404, "/pay": 200, "/companies": 200} {
		if got := openPublic(path).Code; got != want {
			t.Errorf("%s: %d, want %d", path, got, want)
		}
	}
	if national := openPublic("/pay/software-engineer").Body.String(); !strings.Contains(national, "From 33 roles at 10 employers") || strings.Contains(national, "Linked Only") {
		t.Error("pay page counts wrong roles")
	}
}

func TestCompanyDirectory(t *testing.T) {
	publicSiteFixture(t)
	page := openPublic("/companies").Body.String()
	for _, want := range []string{`<a href="/company/acme">Acme</a>`, "<b>7</b>", "$150k to $200k", `aria-current="page">Most open roles`, `rel="canonical" href="https://jobs.example.com/companies"`} {
		if !strings.Contains(page, want) {
			t.Errorf("directory lacks %q", want)
		}
	}
	if strings.Contains(page, "maker-1") || strings.Contains(page, "ZgotmplZ") {
		t.Error("directory lists a company with few roles, or has a broken value")
	}
	for _, order := range directoryOrders[1:] {
		w := openPublic(order.Path)
		if body := w.Body.String(); w.Code != 200 || !strings.Contains(body, `rel="canonical" href="https://jobs.example.com/companies"`) || !strings.Contains(body, `aria-current="page">`+order.Name) {
			t.Errorf("%s: %d", order.Path, w.Code)
		}
		if publicPages.Load().pages[order.Path].indexed {
			t.Errorf("%s would be in the sitemap", order.Path)
		}
	}
}

func TestCompanyDirectoryOrder(t *testing.T) {
	paid := func(low, high, roles int) payGroup { return payGroup{Low: low, High: high, Roles: roles} }
	rows := []companyRow{{Name: "beta", Open: 9, New: 1, Pay: paid(100000, 150000, 5)}, {Name: "Alpha", Open: 9, New: 4, Pay: paid(300000, 390000, 2)}, {Name: "Gamma", Open: 5, New: 2, Pay: paid(200000, 310000, 3)}}
	got := make(map[string]string)
	addDirectory(rows, func(page pageData) {
		for _, row := range page.Companies {
			got[page.Path] += row.Name + " "
			if row.HasPay() != (row.Pay.Bar.Width > 0) || row.Pay.Bar.Start+row.Pay.Bar.Width > 100 {
				t.Errorf("bar of %s: %d + %d", row.Name, row.Pay.Bar.Start, row.Pay.Bar.Width)
			}
		}
		if page.Scale != "$350k" { // Alpha posts too little pay to count.
			t.Errorf("scale %s", page.Scale)
		}
	})
	want := map[string]string{"/companies": "Alpha beta Gamma ", "/companies/pay": "Gamma beta Alpha ", "/companies/new": "Alpha Gamma beta ", "/companies/names": "Alpha beta Gamma "}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("got %v", got)
	}
}

func TestPublicPagesEscapeJobs(t *testing.T) {
	publicSiteFixture(t)
	for path, page := range publicPages.Load().pages {
		for _, bad := range []string{"<script>", "<img src=x", "<b>x", `href="javascript:`} {
			if strings.Contains(string(page.body), bad) {
				t.Errorf("%s holds %q", path, bad)
			}
		}
	}
	if w := openPublic("/company/script-alert-1-script"); w.Code != 200 || !strings.Contains(w.Header().Get("Content-Security-Policy"), "default-src 'none'") {
		t.Errorf("hostile company: %d", w.Code)
	}
}

func TestSitemapAndRobots(t *testing.T) {
	publicSiteFixture(t)
	w := httptest.NewRecorder()
	handleSitemap(w, httptest.NewRequest("GET", "/sitemap.xml", nil))
	sitemap := w.Body.String()
	if !strings.Contains(sitemap, "<loc>https://jobs.example.com/company/acme</loc>") || !strings.Contains(sitemap, `xmlns="http://www.sitemaps.org/schemas/sitemap/0.9"`) || strings.Contains(sitemap, "maker-1") {
		t.Errorf("sitemap: %s", sitemap)
	}
	w = httptest.NewRecorder()
	handleRobots(w, httptest.NewRequest("GET", "/robots.txt", nil))
	if !strings.Contains(w.Body.String(), "Allow: /api/main-list\nDisallow: /api/\n") || !strings.Contains(w.Body.String(), "Sitemap: https://jobs.example.com/sitemap.xml") {
		t.Errorf("robots: %s", w.Body)
	}
}

func TestPublicPagesAreCounted(t *testing.T) {
	publicSiteFixture(t)
	openPublic("/pay", "Referer", "https://www.google.com/")
	openPublic("/pay", "User-Agent", "Googlebot/2.1")
	openPublic("/company/nobody")
	day := siteUsage.pending.Days[time.Now().Format(time.DateOnly)]
	if day.Counts[countPages] != 1 || day.From["google"] != 1 {
		t.Errorf("counted %v", day)
	}
}

func TestCompanyTrendsNeedAMonth(t *testing.T) {
	publicFixture(t)
	os.MkdirAll(jobEventsFolder(), 0700)
	now := time.Date(2027, 3, 20, 12, 0, 0, 0, time.UTC)
	write := func(first time.Time) {
		t.Helper()
		line := func(when time.Time, event, id, posted string) string {
			return fmt.Sprintf(`{"time":%q,"list":"software","event":%q,"id":%q,"company":"Acme","source":"lever","posted":%q}`+"\n", when.Format(time.RFC3339), event, id, posted)
		}
		recent := now.AddDate(0, 0, -5)
		data := line(first, "open", "old", "2027-01-01") + line(recent, "opened", "new", "2027-03-14") + line(recent, "opened", "new", "2027-03-14") +
			line(recent, "opened", "found late", "2026-10-01") + line(recent, "closed", "old", "2027-01-01") + line(recent, "dropped", "other", "")
		if err := os.WriteFile(filepath.Join(jobEventsFolder(), "2027-02.jsonl"), []byte(data), 0600); err != nil {
			t.Fatal(err)
		}
	}
	write(now.AddDate(0, 0, -10))
	if trend := companyTrends(now)["acme"]; trend != nil {
		t.Errorf("a trend from ten days: %+v", trend)
	}
	write(now.AddDate(0, 0, -40))
	young := filepath.Join(jobEventsFolder(), "2027-03.jsonl")
	os.WriteFile(young, []byte(fmt.Sprintf(`{"time":%q,"list":"product","event":"open","id":"p","company":"Acme","source":"lever"}`+"\n", now.AddDate(0, 0, -9).Format(time.RFC3339))), 0600)
	if trend := companyTrends(now)["acme"]; trend != nil {
		t.Errorf("a trend that leaves out a newer list: %+v", trend)
	}
	os.Remove(young)
	if trend := companyTrends(now)["acme"]; trend == nil || trend.opened != 1 || trend.closed != 1 {
		t.Errorf("trend %+v, want 1 opened and 1 closed", trend)
	}
}

func TestCompanySlugs(t *testing.T) {
	for name, want := range map[string]string{"Acme, Inc.": "acme", "Acme": "acme", "Docker, Inc": "docker", "Horizon3.ai": "horizon3-ai", "Block": "block", "A&B Co": "a-and-b", "日本": ""} {
		if got := companySlug(name); got != want {
			t.Errorf("%q: %q, want %q", name, got, want)
		}
	}
}

func TestCompanyInitials(t *testing.T) {
	for name, want := range map[string]string{"Anduril Industries": "AI", "SpaceX": "S", "OCH Technologies, LLC": "OT", "3M": "3", "& Co": "C", "Élan (US) Inc": "ÉU", "": ""} {
		if got := initials(name); got != want {
			t.Errorf("%q: %q, want %q", name, got, want)
		}
	}
	if tone("Acme") != tone("Acme") || tone("") != 0 || tone("日本") < 0 {
		t.Error("a company's color must stay the same")
	}
}
