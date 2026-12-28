package main

import (
	"bytes"
	"encoding/json"
	"github.com/fr4nk3nst1ner/salarysleuth/internal/models"
	"testing"
)

func TestSourceStreamRetainsPartialOnCancellation(t *testing.T) {
	var output bytes.Buffer
	stream := resultStream{out: &output}
	jobs := []models.SalaryInfo{{Company: "Synthetic", Source: "linkedin"}}
	stream.emit("linkedin", "partial", jobs, false)
	stream.cancel()
	decoder := json.NewDecoder(&output)
	var interim, final models.SourceResult
	if decoder.Decode(&interim) != nil || decoder.Decode(&final) != nil {
		t.Fatal("invalid stream")
	}
	if final.Status != "canceled" || !final.Final || len(final.Jobs) != 1 {
		t.Fatal("cancellation lost source or jobs")
	}
}

func TestSourceStreamSeparatesConfigurationWarnings(t *testing.T) {
	var output bytes.Buffer
	stream := resultStream{out: &output}
	warnings := []models.SourceWarning{{Code: "board_not_found", Board: "missing-company", Company: "Missing Company"}}
	stream.emit("greenhouse", "success", nil, true, warnings...)
	warnings[0].Board = "mutated"
	stream.cancel()
	decoder := json.NewDecoder(&output)
	var completed, canceled models.SourceResult
	if decoder.Decode(&completed) != nil || decoder.Decode(&canceled) != nil {
		t.Fatal("invalid stream")
	}
	if completed.Status != "success" || len(completed.Warnings) != 1 || completed.Warnings[0].Board != "missing-company" {
		t.Fatal("warning lost or changed coverage status")
	}
	if len(canceled.Warnings) != 1 || canceled.Warnings[0].Board != "missing-company" {
		t.Fatal("cancellation lost warning")
	}
}
