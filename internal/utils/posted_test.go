package utils

import (
	"testing"
	"time"
)

func TestPostedDay(t *testing.T) {
	for text, want := range map[string]string{
		"2024-12-20T13:53:38-05:00": "2024-12-20", "2026-01-09T23:30:00.123-05:00": "2026-01-10", "2025-11-02": "2025-11-02",
		"": "", "yesterday": "", "1970-01-01": "", "2999-01-01": "",
	} {
		if got := PostedDayIn(text); got != want {
			t.Errorf("%q: got %q, want %q", text, got, want)
		}
	}
	if got := PostedDay(time.UnixMilli(1786469891368)); got != "2026-08-11" {
		t.Errorf("milliseconds: %q", got)
	}
}
