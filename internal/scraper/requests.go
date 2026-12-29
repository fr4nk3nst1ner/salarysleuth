package scraper

import (
	"errors"
	"github.com/fr4nk3nst1ner/salarysleuth/internal/client"
	"github.com/fr4nk3nst1ner/salarysleuth/internal/models"
	"time"
)

// Test seams keep parser/coverage regression checks entirely offline.
var sourceClient = client.CreateProxyHTTPClient
var sourceSleep = time.Sleep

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
