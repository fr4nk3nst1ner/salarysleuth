package main

import (
	"context"
	"net/http"
	"os"

	"github.com/fr4nk3nst1ner/salarysleuth/jobtracker/internal/trace"
)

// traceEnvironment lets the scraper add its spans below the current one.
func traceEnvironment(ctx context.Context) []string {
	if parent := trace.Parent(ctx); parent != "" {
		return append(os.Environ(), "TRACEPARENT="+parent)
	}
	return nil // The same environment as this process.
}

type statusRecorder struct {
	http.ResponseWriter
	status int
}

func (w *statusRecorder) WriteHeader(status int) {
	if w.status == 0 {
		w.status = status
	}
	w.ResponseWriter.WriteHeader(status)
}

// traceRequests names spans after the route, never the address asked for,
// which can hold a visitor's text.
func traceRequests(mux *http.ServeMux) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/health" {
			mux.ServeHTTP(w, r)
			return
		}
		ctx := r.Context()
		if os.Getenv("WEB_BEHIND_PROXY") == "true" { // Continue the proxy's trace.
			ctx = trace.WithParent(ctx, r.Header.Get("Traceparent"))
		}
		method := r.Method
		switch method {
		case "GET", "HEAD", "POST", "PUT", "DELETE", "OPTIONS":
		default:
			method = "OTHER"
		}
		_, route := mux.Handler(r)
		ctx, span := trace.Start(ctx, trace.Server, method+" "+route)
		if span == nil {
			mux.ServeHTTP(w, r)
			return
		}
		recorder := &statusRecorder{ResponseWriter: w}
		defer func() {
			if recorder.status == 0 {
				recorder.status = http.StatusOK
			}
			span.Set("http.request.method", method)
			span.Set("http.route", route)
			span.Set("http.response.status_code", recorder.status)
			if recorder.status >= 500 {
				span.End(http.StatusText(recorder.status))
			}
			span.End("")
		}()
		mux.ServeHTTP(recorder, r.WithContext(ctx))
	})
}

// storageSpan times work on the data files. Call the result when it is done.
func storageSpan(ctx context.Context, name string) func() {
	_, span := trace.Start(ctx, trace.Internal, name)
	span.Set("storage.kind", "file")
	return func() { span.End("") }
}
