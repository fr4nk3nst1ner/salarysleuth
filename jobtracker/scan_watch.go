package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"
)

const (
	scanLateHours      = 26             // The scan is daily and takes a while.
	partialScanGrace   = 48 * time.Hour // One page LinkedIn refused is not news.
	countWorthChecking = 20             // Smaller counts halve by chance.
)

// scanWatch remembers what the operator was last told.
type scanWatch struct {
	Problems []string `json:"problems"`
}

func scanWatchFile() string { return filepath.Join(config.DataDir, "scan_watch.json") }

// startScanWatch messages the operator's Telegram chat when scans stop working.
// The web server does it, so a scan that never starts is noticed too.
func startScanWatch() {
	if config.TelegramBotToken == "" || config.TelegramChatID == "" {
		log.Print("Scan problems: only shown in the Admin panel (set TELEGRAM_BOT_TOKEN and TELEGRAM_CHAT_ID to be messaged)")
		return
	}
	log.Print("Scan problems: messaged on Telegram")
	go func() {
		for range time.Tick(10 * time.Minute) {
			watchScans(time.Now(), sendTelegramMessage)
		}
	}()
}

func watchScans(now time.Time, send func(string) error) {
	store, err := readJobStore()
	problems := scanProblems(store, now)
	problems = append(problems, readyListProblems(now)...)
	problems = append(problems, jobHistoryProblems(store)...)
	if err != nil {
		problems = []string{"The saved jobs can't be read, so nothing can be updated."}
	}
	var told scanWatch
	if data, err := os.ReadFile(scanWatchFile()); err == nil {
		if json.Unmarshal(data, &told) != nil {
			log.Print("Scan problems: ignoring a damaged scan_watch.json")
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		log.Printf("Scan problems: %v", err)
		return // Otherwise the same message would go out every time.
	}
	if strings.Join(problems, "\n") == strings.Join(told.Problems, "\n") {
		return
	}
	text := "✅ SalarySleuth: job scans are working again."
	if len(problems) > 0 {
		text = "⚠️ SalarySleuth job scans need a look:\n• " + strings.Join(problems, "\n• ") + "\n\nJobs found earlier are still shown."
	}
	if err := send(escapeMarkdown(text)); err != nil {
		log.Printf("Scan problems: not sent, trying again later: %v", err)
		return
	}
	data, _ := json.Marshal(scanWatch{Problems: problems})
	if err := writeStore(scanWatchFile(), data); err != nil {
		log.Printf("Scan problems: %v", err)
	}
}

// scanProblems says what is wrong, in words that stay the same until it changes.
func scanProblems(store JobStore, now time.Time) []string {
	var problems []string
	var latest time.Time
	for source, health := range store.Sources {
		if health.LastAttempt.After(latest) {
			latest = health.LastAttempt
		}
		name := strings.ToUpper(source[:1]) + source[1:]
		if source == "linkedin" {
			name = "LinkedIn"
		}
		few, share := 2, "half"
		if source == "linkedin" {
			few, share = 4, "a quarter of" // It reads more on some days than on others.
		}
		switch {
		case health.Status == "failed":
			problems = append(problems, name+" could not be read.")
		case health.Status == "partial" && health.LastAttempt.Sub(health.LastSuccess) > partialScanGrace:
			problems = append(problems, name+" has been only partly read for days.")
		case health.Usual >= countWorthChecking && health.Found < health.Usual/few:
			problems = append(problems, name+" returned less than "+share+" its usual number of jobs.")
		}
		var missing []string
		for _, warning := range health.Warnings {
			if warning.Code == "board_not_found" {
				missing = append(missing, warning.Company)
			}
		}
		if len(missing) > 0 {
			sort.Strings(missing)
			problems = append(problems, fmt.Sprintf("%s no longer has a job board for %s.", name, strings.Join(missing, ", ")))
		}
	}
	sort.Strings(problems)
	if late := scanLateAfter(); late > 0 && !latest.IsZero() && now.Sub(latest) > late {
		problems = append(problems, "No scan has finished since "+latest.Format("Mon, Jan 2 at 3:04 PM")+".")
	}
	return problems
}

// scanLateAfter allows for scans that aren't daily; 0 turns the check off.
func scanLateAfter() time.Duration {
	if hours, err := strconv.Atoi(os.Getenv("SCAN_LATE_HOURS")); err == nil && hours >= 0 {
		return time.Duration(hours) * time.Hour
	}
	return scanLateHours * time.Hour
}

// usualCount follows growth at once and a drop slowly, so a lasting drop is
// reported once and then becomes normal.
func usualCount(usual, found int) int { return max(found, usual*9/10) }
