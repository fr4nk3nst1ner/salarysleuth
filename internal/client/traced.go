package client

import (
	"io"
	"net/http"
	"strings"

	"github.com/fr4nk3nst1ner/salarysleuth/internal/trace"
)

// Traced records a span for each request that goes out.
func Traced(next http.RoundTripper) http.RoundTripper {
	if next == nil {
		next = http.DefaultTransport
	}
	return tracedTransport{next}
}

type tracedTransport struct{ next http.RoundTripper }

func (t tracedTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	return tracedRequest(req, t.next, func() string { return "" })
}

// tracedRequest leaves out the query, which holds the search words.
func tracedRequest(req *http.Request, next http.RoundTripper, proxy func() string) (*http.Response, error) {
	name := "company board"
	switch {
	case strings.Contains(req.URL.Path, "/jobPosting/"):
		name = "LinkedIn job page"
	case strings.HasSuffix(req.URL.Hostname(), "linkedin.com"):
		name = "LinkedIn search page"
	}
	ctx, span := trace.Start(req.Context(), trace.Client, name)
	span.Set("http.request.method", req.Method)
	span.Set("server.address", req.URL.Hostname())
	resp, err := next.RoundTrip(req.WithContext(ctx))
	if addr := proxy(); addr != "" {
		span.Set("proxy.address", addr)
	} else {
		span.Set("proxy.address", "none")
	}
	if err != nil {
		span.End("request failed")
		return nil, err
	}
	span.Set("http.response.status_code", resp.StatusCode)
	problem := ""
	if resp.StatusCode >= 400 {
		problem = resp.Status
	}
	resp.Body = tracedBody{resp.Body, func() { span.End(problem) }}
	return resp, nil
}

// tracedBody ends the span once the reply was read, since a large one takes a
// while to arrive.
type tracedBody struct {
	io.ReadCloser
	end func()
}

func (b tracedBody) Close() error {
	defer b.end()
	return b.ReadCloser.Close()
}
