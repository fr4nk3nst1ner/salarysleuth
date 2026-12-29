package main

import (
	"encoding/json"
	"github.com/fr4nk3nst1ner/salarysleuth/internal/models"
	"io"
	"sync"
	"time"
)

type resultStream struct {
	mu     sync.Mutex
	out    io.Writer
	latest models.SourceResult
	sent   time.Time
}

func (s *resultStream) emit(source, status string, jobs []models.SalaryInfo, final bool, warnings ...models.SourceWarning) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.latest = models.SourceResult{Version: 1, Source: source, Status: status, Jobs: append([]models.SalaryInfo(nil), jobs...), Final: final}
	s.latest.Warnings = append([]models.SourceWarning(nil), warnings...)
	// Every event repeats all jobs so far, so send progress only now and then.
	if !final && len(jobs) > 100 && time.Since(s.sent) < 5*time.Second {
		return
	}
	s.sent = time.Now()
	json.NewEncoder(s.out).Encode(s.latest)
}

func (s *resultStream) cancel() {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.latest.Source != "" {
		s.latest.Status = "canceled"
		s.latest.Final = true
		json.NewEncoder(s.out).Encode(s.latest)
	}
}
