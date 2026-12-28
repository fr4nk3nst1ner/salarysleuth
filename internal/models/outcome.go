package models

import (
	"errors"
	"fmt"
)

// CoverageError distinguishes an incomplete source from a successful empty search.
type CoverageError struct{ Completed, Failed int }

func (e *CoverageError) Error() string {
	return fmt.Sprintf("incomplete coverage: %d requests succeeded, %d failed or skipped", e.Completed, e.Failed)
}

func SourceStatus(err error) string {
	if err == nil {
		return "success"
	}
	var coverage *CoverageError
	if errors.As(err, &coverage) && coverage.Completed > 0 {
		return "partial"
	}
	return "failed"
}

// SourceResult is the version 1 JSON-lines protocol shared by CLI consumers.
// Interim events contain cumulative jobs; only a final success permits retirement.
type SourceWarning struct {
	Code    string `json:"code"`
	Board   string `json:"board"`
	Company string `json:"company"`
}

type SourceResult struct {
	Version  int             `json:"version"`
	Source   string          `json:"source"`
	Status   string          `json:"status"`
	Jobs     []SalaryInfo    `json:"jobs"`
	Final    bool            `json:"final"`
	Error    string          `json:"error,omitempty"`
	Warnings []SourceWarning `json:"warnings,omitempty"`
}

func (p *ScrapeProgress) Update(jobs []SalaryInfo) {
	p.FoundJobs = len(jobs)
	if p.OnResults != nil {
		p.OnResults(jobs)
	}
}
