package main

import (
	"encoding/json"
	"github.com/fr4nk3nst1ner/salarysleuth/internal/models"
	"io"
	"sync"
)

type resultStream struct {
	mu     sync.Mutex
	out    io.Writer
	latest models.SourceResult
}

func (s *resultStream) emit(source, status string, jobs []models.SalaryInfo, final bool, warnings ...models.SourceWarning) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.latest = models.SourceResult{Version: 1, Source: source, Status: status, Jobs: append([]models.SalaryInfo(nil), jobs...), Final: final}
	s.latest.Warnings = append([]models.SourceWarning(nil), warnings...)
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
