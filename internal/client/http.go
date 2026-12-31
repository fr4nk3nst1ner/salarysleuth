package client

import (
	"compress/gzip"
	"crypto/tls"
	"errors"
	"fmt"
	"io"
	"math/rand"
	"net"
	"net/http"
	"net/url"
	"strings"
	"time"
)

const (
	timeout  = 30 * time.Second
	maxReply = 256 << 20 // Once unpacked. Large boards send 40 MB.
)

var userAgents = []string{
	"Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/91.0.4472.124 Safari/537.36",
	"Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/91.0.4472.124 Safari/537.36",
	"Mozilla/5.0 (Windows NT 10.0; Win64; x64; rv:89.0) Gecko/20100101 Firefox/89.0",
	"Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) AppleWebKit/605.1.15 (KHTML, like Gecko) Version/14.1.1 Safari/605.1.15",
}

// CreateProxyHTTPClient validates an explicit HTTP(S) or SOCKS proxy and verifies TLS.
func CreateProxyHTTPClient(proxyURL string) (*http.Client, error) {
	return CreateHTTPClient(proxyURL)
}

// CreateHTTPClient uses the operating system trust store; there is no insecure fallback.
func CreateHTTPClient(proxyURL string) (*http.Client, error) {
	transport := http.DefaultTransport.(*http.Transport).Clone()
	transport.TLSClientConfig = &tls.Config{MinVersion: tls.VersionTLS12}
	if proxyURL != "" {
		proxy, err := url.Parse(proxyURL)
		if err != nil || proxy.Hostname() == "" || (proxy.Scheme != "http" && proxy.Scheme != "https" && proxy.Scheme != "socks5" && proxy.Scheme != "socks5h") || (proxy.Path != "" && proxy.Path != "/") || proxy.RawQuery != "" || proxy.Fragment != "" {
			return nil, fmt.Errorf("invalid proxy: use an absolute http(s)://host:port or socks5(h)://host:port URL")
		}
		transport.Proxy = http.ProxyURL(proxy)
	}
	return &http.Client{Transport: transport, Timeout: timeout, CheckRedirect: sameSiteOnly}, nil
}

// sameSiteOnly keeps a job site from sending requests elsewhere, such as to a
// private address on this computer's network.
func sameSiteOnly(req *http.Request, via []*http.Request) error {
	if len(via) >= 10 {
		return errors.New("too many redirects")
	}
	from, to := via[0].URL, req.URL
	if from.Scheme == "https" && to.Scheme != "https" || siteOf(from.Hostname()) != siteOf(to.Hostname()) {
		return errors.New("refused a redirect to another site")
	}
	return nil
}

// siteOf is example.com for www.example.com. The job sites all have such names.
func siteOf(host string) string {
	host = strings.ToLower(strings.TrimSuffix(host, "."))
	if labels := strings.Split(host, "."); len(labels) > 2 && net.ParseIP(host) == nil {
		return strings.Join(labels[len(labels)-2:], ".")
	}
	return host
}

// GetRandomHeaders returns a set of randomized HTTP headers that closely mimic a real browser
func GetRandomHeaders() http.Header {
	headers := http.Header{}

	// Get random user agent
	userAgent := userAgents[rand.Intn(len(userAgents))]
	headers.Set("User-Agent", userAgent)

	// Common headers
	headers.Set("Accept", "text/html,application/xhtml+xml,application/xml;q=0.9,image/avif,image/webp,*/*;q=0.8")
	headers.Set("Accept-Language", "en-US,en;q=0.9")
	headers.Set("Accept-Encoding", "gzip")
	headers.Set("Connection", "keep-alive")
	headers.Set("DNT", "1")
	headers.Set("Upgrade-Insecure-Requests", "1")

	// Add random viewport and screen dimensions
	width := 1200 + rand.Intn(400)
	height := 800 + rand.Intn(400)
	headers.Set("Viewport-Width", fmt.Sprintf("%d", width))
	headers.Set("Sec-CH-UA-Platform", `"Windows"`)
	headers.Set("Sec-CH-UA", `"Google Chrome";v="91", "Chromium";v="91"`)
	headers.Set("Sec-CH-UA-Mobile", "?0")
	headers.Set("Sec-Fetch-Dest", "document")
	headers.Set("Sec-Fetch-Mode", "navigate")
	headers.Set("Sec-Fetch-Site", "none")
	headers.Set("Sec-Fetch-User", "?1")
	headers.Set("Device-Memory", "8")
	headers.Set("DPR", "2")
	headers.Set("Viewport-Height", fmt.Sprintf("%d", height))

	return headers
}

// ReadResponseBody reads the response body, handling gzip compression if necessary
func ReadResponseBody(resp *http.Response) ([]byte, error) {
	var reader io.ReadCloser
	var err error

	switch strings.ToLower(strings.TrimSpace(strings.Join(resp.Header.Values("Content-Encoding"), ","))) {
	case "gzip":
		reader, err = gzip.NewReader(resp.Body)
		if err != nil {
			return nil, fmt.Errorf("failed to create gzip reader: %v", err)
		}
		defer reader.Close()
	case "", "identity":
		reader = resp.Body
	default:
		return nil, fmt.Errorf("unsupported response content encoding")
	}

	body, err := io.ReadAll(io.LimitReader(reader, maxReply+1))
	if err == nil && len(body) > maxReply {
		return nil, errors.New("reply is too large")
	}
	return body, err
}
