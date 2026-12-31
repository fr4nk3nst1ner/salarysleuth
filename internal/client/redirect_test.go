package client

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
)

func TestRedirectsStayOnTheSite(t *testing.T) {
	for _, c := range []struct {
		from, to string
		allowed  bool
	}{
		{"https://www.example.com/a", "https://www.example.com/b", true},
		{"https://api.example.com/a", "https://jobs.example.com/b", true},
		{"https://api.example.com/a", "https://EXAMPLE.com./b", true},
		{"https://api.example.com/a", "http://api.example.com/a", false},
		{"https://api.example.com/a", "https://example.net/a", false},
		{"https://api.example.com/a", "https://notexample.com/a", false},
		{"https://api.example.com/a", "https://169.254.169.254/latest", false},
		{"https://api.example.com/a", "https://10.20.0.15/", false},
		{"https://api.example.com/a", "https://[::1]/", false},
		{"https://1.2.3.4/a", "https://5.6.3.4/a", false},
	} {
		from, _ := url.Parse(c.from)
		to, _ := url.Parse(c.to)
		if err := sameSiteOnly(&http.Request{URL: to}, []*http.Request{{URL: from}}); (err == nil) != c.allowed {
			t.Errorf("%s to %s: %v", c.from, c.to, err)
		}
	}
	reached := false
	private := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { reached = true }))
	defer private.Close()
	site := httptest.NewServer(http.RedirectHandler(strings.Replace(private.URL, "127.0.0.1", "localhost", 1), http.StatusFound))
	defer site.Close()
	client, err := CreateHTTPClient("")
	if err != nil {
		t.Fatal(err)
	}
	if resp, err := client.Get(site.URL); err == nil || reached {
		t.Errorf("followed a redirect elsewhere: %v", resp)
	}
}
