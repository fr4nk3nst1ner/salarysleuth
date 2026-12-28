package client

import (
	"bytes"
	"compress/gzip"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestHTTPSRequiresTrustedCertificate(t *testing.T) {
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.Write([]byte("private")) }))
	defer server.Close()
	client, createErr := CreateHTTPClient("")
	if createErr != nil {
		t.Fatal(createErr)
	}
	response, err := client.Get(server.URL)
	if response != nil {
		response.Body.Close()
	}
	if err == nil {
		t.Fatal("untrusted HTTPS certificate accepted")
	}
}

func TestOnlySupportedEncodingsAdvertised(t *testing.T) {
	if value := GetRandomHeaders().Get("Accept-Encoding"); value != "gzip" {
		t.Fatalf("unsupported encodings advertised: %s", value)
	}
}

func TestResponseEncoding(t *testing.T) {
	var body bytes.Buffer
	w := gzip.NewWriter(&body)
	w.Write([]byte("synthetic"))
	w.Close()
	for _, entry := range []struct {
		encoding, body string
		fail           bool
	}{{"", "synthetic", false}, {"identity", "synthetic", false}, {"gzip", body.String(), false}, {"br", "unreadable", true}, {"gzip, br", "unreadable", true}} {
		response := &http.Response{Header: make(http.Header), Body: io.NopCloser(strings.NewReader(entry.body))}
		response.Header.Set("Content-Encoding", entry.encoding)
		got, err := ReadResponseBody(response)
		if entry.fail {
			if err == nil {
				t.Errorf("%s silently accepted", entry.encoding)
			}
		} else if err != nil || string(got) != "synthetic" {
			t.Errorf("%s: %q %v", entry.encoding, got, err)
		}
	}
}

func TestRepeatedContentEncodingRejected(t *testing.T) {
	response := &http.Response{Header: make(http.Header), Body: io.NopCloser(strings.NewReader("unsupported"))}
	response.Header.Add("Content-Encoding", "identity")
	response.Header.Add("Content-Encoding", "br")
	if _, err := ReadResponseBody(response); err == nil {
		t.Fatal("second Content-Encoding ignored")
	}
}

func TestProxyValidation(t *testing.T) {
	for _, value := range []string{"localhost:8080", "http://", "ftp://example.test:80", "http://example.test/path", "http://secret:password@example.test:bad"} {
		for _, create := range []func(string) (*http.Client, error){CreateHTTPClient, CreateProxyHTTPClient} {
			if _, err := create(value); err == nil {
				t.Errorf("invalid proxy accepted: %q", value)
			} else if strings.Contains(err.Error(), "password") {
				t.Fatal("proxy error exposes credentials")
			}
		}
	}
	for _, value := range []string{"http://127.0.0.1:8080", "https://example.test:8443", "socks5://example.test:1080", "socks5h://example.test:1080"} {
		client, err := CreateProxyHTTPClient(value)
		if err != nil {
			t.Fatal(err)
		}
		transport := client.Transport.(*http.Transport)
		if transport.TLSClientConfig.InsecureSkipVerify {
			t.Fatal("proxy disabled certificate checks")
		}
		request, _ := http.NewRequest("GET", "https://example.test", nil)
		proxy, _ := transport.Proxy(request)
		if proxy.String() != value {
			t.Fatal("explicit proxy ignored")
		}
	}
}
