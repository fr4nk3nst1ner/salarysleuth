package client

import (
	"encoding/hex"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/fr4nk3nst1ner/salarysleuth/internal/trace"
)

func TestRequestSpansShowTheProxyAndNoPrivateText(t *testing.T) {
	var sent string
	collector := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		sent += r.URL.Path + string(body)
	}))
	defer collector.Close()
	t.Setenv("OTEL_EXPORTER_OTLP_ENDPOINT", collector.URL)
	t.Setenv("TRACEPARENT", "00-0123456789abcdef0123456789abcdef-0123456789abcdef-01")
	url := okSite(t)
	client := rotationFixture(t, &fakeProxy{})
	addr := client.Transport.(*rotator).addrs[0]
	get(t, client, url+"/search?keywords=secret-search")
	trace.Flush()
	traceID, _ := hex.DecodeString("0123456789abcdef0123456789abcdef")
	for _, want := range []string{"/v1/traces", "company board", "proxy.address", addr, "salarysleuth", string(traceID)} {
		if !strings.Contains(sent, want) {
			t.Errorf("missing %q", want)
		}
	}
	for _, private := range []string{"secret-search", "hidden-word", "someone"} {
		if strings.Contains(sent, private) {
			t.Errorf("span holds %s", private)
		}
	}
}
