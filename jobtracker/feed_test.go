package main

import (
	"encoding/xml"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

type readFeed struct {
	Title string `xml:"channel>title"`
	Link  string `xml:"channel>link"`
	Items []struct {
		Title string `xml:"title"`
		Link  string `xml:"link"`
		Text  string `xml:"description"`
	} `xml:"channel>item"`
}

func getFeed(t *testing.T, query string) (int, readFeed) {
	t.Helper()
	w := httptest.NewRecorder()
	handleFeed(w, httptest.NewRequest("GET", "/feed.xml"+query, nil))
	var feed readFeed
	if w.Code == 200 {
		if err := xml.Unmarshal(w.Body.Bytes(), &feed); err != nil {
			t.Fatalf("%s: %v", query, err)
		}
	}
	return w.Code, feed
}

func TestFeeds(t *testing.T) {
	publicFixture(t)
	t.Setenv("WEB_SITE_URL", "https://jobs.example.com")
	now := time.Now()
	job := func(id, title, source string, days int) Job {
		return Job{ID: id, Title: title, Company: "Acme & <Sons>", Location: "Remote", SalaryRange: "$150,000 - $200,000", Source: source, URL: "https://boards.example/" + id, FirstSeen: now.AddDate(0, 0, -days)}
	}
	unsafe := job("unsafe", "Security Engineer Unsafe", "lever", 1)
	unsafe.URL = "javascript:alert(1)"
	saveJobs(t, job("a", "Security Engineer", "lever", 2), job("b", "Penetration Tester", "ashby", 1), job("old", "Red Teamer", "lever", 40), job("li", "Red Team Lead", "linkedin", 1), unsafe)
	if err := readyLists[1].save(JobStore{LastUpdated: now, Jobs: []Job{job("d", "DevOps Engineer", "lever", 1)}}); err != nil {
		t.Fatal(err)
	}
	code, feed := getFeed(t, "")
	if code != 200 || len(feed.Items) != 2 || feed.Items[0].Title != "Penetration Tester at Acme & <Sons>" || !strings.HasPrefix(feed.Items[0].Text, "Acme &amp; &lt;Sons&gt; · Remote · $150,000") {
		t.Fatalf("main feed: %d %+v", code, feed)
	}
	if _, feed = getFeed(t, "?q=engineer&remote=1&unknown=x&pay=abc"); len(feed.Items) != 1 || feed.Link != "https://jobs.example.com/#q=engineer&remote=1" {
		t.Errorf("filtered feed: %+v", feed)
	}
	if _, feed = getFeed(t, "?list=devops&category=none"); len(feed.Items) != 1 || feed.Title != "SalarySleuth: DevOps and SRE" || feed.Link != "https://jobs.example.com/#list=devops" {
		t.Errorf("list feed: %+v", feed)
	}
	if code, _ = getFeed(t, "?list=nothing"); code != 404 {
		t.Errorf("unknown list: %d", code)
	}
	saveJobs(t, job("a", "Security Engineer", "lever", 2))
	feeds.state = "" // Files saved within a clock tick look the same.
	if _, feed = getFeed(t, ""); len(feed.Items) != 1 {
		t.Errorf("a new scan isn't in the feed: %+v", feed)
	}
	for range 60 {
		code, _ = getFeed(t, "")
	}
	if code != 429 {
		t.Errorf("no limit: %d", code)
	}
}

func TestFilterLinksRoundTrip(t *testing.T) {
	filter := ListFilter{Text: "a b", Category: "appsec", Level: "senior", Certification: "oscp", Source: "lever", MinPay: 100000, Place: "Austin, TX", Hide: "x,y",
		MaxYears: 5, Days: 30, Clearance: "hide", Visa: "yes", Skills: "Go,C++", Remote: true, HasPay: true, Excluded: true, International: true}
	r := httptest.NewRequest("GET", "/feed.xml?"+filter.link(), nil)
	if got := filterFrom(r.URL.Query()); got != filter {
		t.Errorf("%+v, want %+v", got, filter)
	}
}
