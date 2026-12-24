package scraper

import (
	"io"
	"net/http"
	"strings"
	"testing"
)

type jobsTransport func(*http.Request) string

func (f jobsTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(f(r)))}, nil
}

func TestJobsAPI(t *testing.T) {
	previous := http.DefaultTransport
	t.Cleanup(func() { http.DefaultTransport = previous })
	t.Setenv("THEJOBSAPI_KEY", "dummy")
	calls := 0
	http.DefaultTransport = jobsTransport(func(r *http.Request) string {
		calls++
		q := r.URL.Query()
		if r.Header.Get("Authorization") != "" || r.URL.Path != "/v1/demo/jobs" || q.Get("title") != "Engineer" || q.Get("remote") != "true" || q.Get("city") != "Austin" {
			t.Fatalf("unexpected demo request: %s", r.URL)
		}
		if calls == 1 {
			return `{"jobs":[],"next_cursor":"a+b"}`
		}
		if q.Get("cursor") != "a+b" {
			t.Fatal("missing cursor")
		}
		return `{"jobs":[{"title":"Engineer","organization":"Acme","url":"https://example.org/1","salary":{"min":20.5,"max":25,"currency":"USD","period":"HOUR"}}],"next_cursor":"last"}`
	})
	jobs, err := SearchTheJobsAPI("thejobsapi-demo", "Engineer", "Austin", "", true, false, false, 2)
	if err != nil || calls != 2 || len(jobs) != 1 || jobs[0].SalaryRange != "20.5 - 25 USD/hour" || jobs[0].LevelSalary != "" {
		t.Fatalf("unexpected result: %+v, %v", jobs, err)
	}
	http.DefaultTransport = jobsTransport(func(r *http.Request) string {
		if r.Header.Get("Authorization") != "Bearer dummy" || r.URL.Path != "/v1/jobs" || r.URL.Query().Get("q") != "Go" || r.URL.Query().Has("city") {
			t.Fatal("bad account request")
		}
		return `{"jobs":[]}`
	})
	if _, err := SearchTheJobsAPI("thejobsapi", "Go", "United States", "", false, false, false, 1); err != nil {
		t.Fatal(err)
	}
	t.Setenv("THEJOBSAPI_KEY", "")
	if _, err := SearchTheJobsAPI("thejobsapi", "Go", "", "", false, false, false, 1); err == nil {
		t.Fatal("expected missing key error")
	}
}
