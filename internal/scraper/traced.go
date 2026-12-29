package scraper

import (
	"fmt"
	"net/http"
	"os"

	"github.com/fr4nk3nst1ner/salarysleuth/internal/client"
)

// linkedInClient changes address for each request if a rotating proxy is set.
// Company boards don't limit requests, and a proxy only slows them down.
func linkedInClient(proxyURL string) (*http.Client, error) {
	if client.Rotates(proxyURL) {
		rotating, err := client.CreateRotatingHTTPClient()
		if err != nil {
			fmt.Fprintln(os.Stderr, "Proxy rotation:", err) // The tracker logs this line.
		}
		return rotating, err
	}
	return tracedClient(proxyURL)
}

func tracedClient(proxyURL string) (*http.Client, error) {
	httpClient, err := sourceClient(proxyURL)
	if err != nil {
		return nil, err
	}
	traced := *httpClient
	traced.Transport = client.Traced(httpClient.Transport)
	return &traced, nil
}
