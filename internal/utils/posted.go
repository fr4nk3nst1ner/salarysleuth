package utils

import "time"

// PostedDay is the day a job was posted, such as "2026-12-29", or "" for a
// date that can't be right.
func PostedDay(posted time.Time) string {
	if posted.Year() < 2010 || posted.After(time.Now().Add(24*time.Hour)) {
		return ""
	}
	return posted.UTC().Format(time.DateOnly)
}

// PostedDayIn reads the ways sources write a date, with or without the time.
func PostedDayIn(text string) string {
	for _, layout := range []string{time.RFC3339, time.DateOnly} {
		if posted, err := time.Parse(layout, text); err == nil {
			return PostedDay(posted)
		}
	}
	return ""
}
