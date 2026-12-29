package main

import (
	"bytes"
	"encoding/hex"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"

	"github.com/fr4nk3nst1ner/salarysleuth/jobtracker/internal/trace"
)

func TestTraceCopiesMatch(t *testing.T) {
	ours, err := os.ReadFile("internal/trace/trace.go")
	theirs, otherErr := os.ReadFile("../internal/trace/trace.go")
	if err != nil || otherErr != nil || !bytes.Equal(ours, theirs) {
		t.Fatal("copy internal/trace/trace.go to jobtracker/internal/trace/trace.go")
	}
}

func TestWebSpansNameTheRouteOnly(t *testing.T) {
	var sent string
	parent, _ := hex.DecodeString("0123456789abcdef0123456789abcdef")
	collector := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		sent += string(body)
	}))
	defer collector.Close()
	mux := http.NewServeMux()
	mux.HandleFunc("/api/history/results/", func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(http.StatusBadGateway) })
	mux.HandleFunc("/health", func(w http.ResponseWriter, r *http.Request) {})
	ask := func(method, path string) {
		r := httptest.NewRequest(method, path, nil)
		r.Header.Set("Traceparent", "00-0123456789abcdef0123456789abcdef-0123456789abcdef-01")
		traceRequests(mux).ServeHTTP(httptest.NewRecorder(), r)
	}

	t.Setenv("OTEL_EXPORTER_OTLP_ENDPOINT", "")
	ask("GET", "/api/history/results/off")
	t.Setenv("OTEL_EXPORTER_OTLP_ENDPOINT", collector.URL)
	ask("GET", "/health")
	trace.Flush()
	if sent != "" {
		t.Fatalf("sent %s", sent)
	}
	ask("INVENTED", "/api/history/results/my-text?q=my-text")
	trace.Flush()
	if strings.Contains(sent, string(parent)) {
		t.Error("trusted a visitor's trace without a proxy")
	}
	t.Setenv("WEB_BEHIND_PROXY", "true")
	ask("GET", "/api/history/results/my-text")
	trace.Flush()
	for _, want := range []string{"OTHER /api/history/results/", "GET /api/history/results/", "Bad Gateway", string(parent)} {
		if !strings.Contains(sent, want) {
			t.Errorf("missing %q", want)
		}
	}
	if strings.Contains(sent, "my-text") || strings.Contains(sent, "INVENTED") {
		t.Errorf("visitor text in %s", sent)
	}
}
