package scraper

import (
	"errors"
	"github.com/fr4nk3nst1ner/salarysleuth/internal/client"
	"github.com/fr4nk3nst1ner/salarysleuth/internal/models"
	"net/http"
	"time"
)

// Test seams keep parser/coverage regression checks entirely offline.
var sourceClient = client.CreateProxyHTTPClient
var sourceSleep = time.Sleep

// linkedInClient changes address for each request if a rotating proxy is set.
// Company boards don't limit requests, and a proxy only slows them down.
func linkedInClient(proxyURL string) (*http.Client, error) {
	if client.Rotates(proxyURL) {
		return client.CreateRotatingHTTPClient()
	}
	return sourceClient(proxyURL)
}

var errBoardNotFound = errors.New("company board returned HTTP 404")

// A strict majority of missing boards is suspicious, even if other requests work.
// Isolated missing boards are configuration warnings, not request failures.
func boardCoverageError(completed, failed, missing, attempted int) error {
	if missing*2 > attempted {
		failed += missing
	}
	if failed > 0 {
		return &models.CoverageError{Completed: completed, Failed: failed}
	}
	return nil
}
