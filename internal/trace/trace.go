// Package trace records OpenTelemetry spans and sends them over OTLP/HTTP, which
// Tempo, Jaeger and collectors accept. It does nothing unless
// OTEL_EXPORTER_OTLP_ENDPOINT is set. The scraper and the tracker are separate
// modules, so each has the same copy of this file.
//
// Never put search words, account names, visitor addresses or logins in a span.
package trace

import (
	"context"
	"os"
	"sync"
	"time"

	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/codes"
	"go.opentelemetry.io/otel/exporters/otlp/otlptrace/otlptracehttp"
	"go.opentelemetry.io/otel/propagation"
	"go.opentelemetry.io/otel/sdk/resource"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	oteltrace "go.opentelemetry.io/otel/trace"
)

const (
	Internal = oteltrace.SpanKindInternal
	Server   = oteltrace.SpanKindServer
	Client   = oteltrace.SpanKindClient

	sendLimit = 3 * time.Second
	// A search waits for its scrapers to exit, so a stuck collector must not hold them.
	flushLimit = time.Second
)

var (
	mu       sync.Mutex
	provider *sdktrace.TracerProvider
	target   string
)

// current returns the provider for the endpoint in the environment, or nil.
func current() *sdktrace.TracerProvider {
	endpoint := os.Getenv("OTEL_EXPORTER_OTLP_ENDPOINT")
	mu.Lock()
	defer mu.Unlock()
	if endpoint == target {
		return provider
	}
	provider, target = nil, endpoint
	if endpoint == "" {
		return nil
	}
	// A collector that is down must not fill the log or slow anything.
	otel.SetErrorHandler(otel.ErrorHandlerFunc(func(error) {}))
	exporter, err := otlptracehttp.New(context.Background(), otlptracehttp.WithTimeout(sendLimit))
	if err != nil {
		return nil
	}
	provider = sdktrace.NewTracerProvider(
		sdktrace.WithBatcher(exporter, sdktrace.WithBatchTimeout(2*time.Second)),
		sdktrace.WithResource(resource.NewSchemaless(attribute.String("service.name", "salarysleuth"))),
	)
	return provider
}

// Span is one timed step. A nil Span is valid and does nothing.
type Span struct{ span oteltrace.Span }

// Start begins a span below the one in the context, if there is one, or else
// below the one that started this process (TRACEPARENT).
func Start(ctx context.Context, kind oteltrace.SpanKind, name string) (context.Context, *Span) {
	provider := current()
	if provider == nil {
		return ctx, nil
	}
	if !oteltrace.SpanContextFromContext(ctx).IsValid() {
		ctx = WithParent(ctx, os.Getenv("TRACEPARENT"))
	}
	ctx, span := provider.Tracer("salarysleuth").Start(ctx, name, oteltrace.WithSpanKind(kind))
	return ctx, &Span{span}
}

// WithParent continues a trace from a traceparent header.
func WithParent(ctx context.Context, header string) context.Context {
	return propagation.TraceContext{}.Extract(ctx, propagation.MapCarrier{"traceparent": header})
}

// Parent is the current span as a traceparent header, or "".
func Parent(ctx context.Context) string {
	carrier := propagation.MapCarrier{}
	propagation.TraceContext{}.Inject(ctx, carrier)
	return carrier["traceparent"]
}

// ID is the current trace's ID for log lines, or "".
func ID(ctx context.Context) string {
	if span := oteltrace.SpanContextFromContext(ctx); span.IsValid() {
		return span.TraceID().String()
	}
	return ""
}

// Set adds a detail: a string, a bool or a whole number.
func (s *Span) Set(key string, value interface{}) {
	if s == nil {
		return
	}
	switch v := value.(type) {
	case int:
		s.span.SetAttributes(attribute.Int(key, v))
	case bool:
		s.span.SetAttributes(attribute.Bool(key, v))
	case string:
		s.span.SetAttributes(attribute.String(key, v))
	}
}

// End finishes the span. A problem marks it as failed. Only the first call counts.
func (s *Span) End(problem string) {
	if s == nil {
		return
	}
	if problem != "" {
		s.span.SetStatus(codes.Error, problem)
	}
	s.span.End()
}

// Flush sends finished spans. Call it before the program exits.
func Flush() {
	if provider := current(); provider != nil {
		ctx, cancel := context.WithTimeout(context.Background(), flushLimit)
		defer cancel()
		provider.ForceFlush(ctx)
	}
}
