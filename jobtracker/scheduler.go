package main

import (
	"context"
	"fmt"
	"log"
	"sync"
	"time"
)

var (
	schedulerMu      sync.Mutex
	schedulerRunning bool
)

func startScheduler() {
	schedulerMu.Lock()
	if schedulerRunning {
		schedulerMu.Unlock()
		return
	}
	schedulerRunning = true
	schedulerMu.Unlock()

	log.Println("Scan scheduler started (checks every 60 seconds)")
	go schedulerLoop()
}

func schedulerLoop() {
	for {
		time.Sleep(60 * time.Second)
		checkAndRunSchedules()
	}
}

func checkAndRunSchedules() {
	now := time.Now()
	allAlerts := loadAllUserAlerts()

	for username, cfg := range allAlerts {
		if !cfg.Telegram.Enabled || !cfg.Telegram.Verified {
			continue
		}

		for i, sched := range cfg.Schedules {
			if !sched.Enabled {
				continue
			}
			if !shouldRunNow(sched, now) {
				continue
			}

			log.Printf("Scheduler: running scan '%s' for user %s", sched.Name, username)
			go executeScheduledScan(username, cfg, i)
		}
	}
}

func shouldRunNow(sched ScheduledScan, now time.Time) bool {
	if now.Hour() != sched.Hour || now.Minute() != sched.Minute {
		return false
	}

	if sched.LastRun != "" {
		lastRun, err := time.Parse(time.RFC3339, sched.LastRun)
		if err == nil && now.Sub(lastRun) < 23*time.Hour {
			return false
		}
	}

	weekday := int(now.Weekday())

	switch sched.Schedule {
	case "daily":
		return true
	case "weekdays":
		return weekday >= 1 && weekday <= 5
	case "weekly":
		return weekday == 1 // Monday
	case "custom":
		for _, d := range sched.Days {
			if d == weekday {
				return true
			}
		}
		return false
	}
	return false
}

func executeScheduledScan(username string, cfg UserAlertConfig, schedIdx int) {
	if schedIdx < 0 || schedIdx >= len(cfg.Schedules) || cfg.loadErr != nil {
		return
	}
	if err := withAlertOwner(username, cfg, func() error { return nil }); err != nil {
		return
	}
	sched := cfg.Schedules[schedIdx]
	var jobs []Job
	var err error
	var resultMsg string

	if sched.Type == "default" {
		jobs, err = runScheduledDefaultScan()
		if err != nil {
			resultMsg = fmt.Sprintf("Error: %v", err)
			log.Printf("Scheduler: default scan failed for %s: %v", username, err)
		} else {
			resultMsg = fmt.Sprintf("Found %d jobs", len(jobs))
		}
	} else if sched.Type == "custom" && sched.Query != "" {
		jobs, err = runScheduledCustomScan(sched.Query)
		if err != nil {
			resultMsg = fmt.Sprintf("Error: %v", err)
			log.Printf("Scheduler: custom scan '%s' failed for %s: %v", sched.Query, username, err)
		} else {
			resultMsg = fmt.Sprintf("Found %d jobs for '%s'", len(jobs), sched.Query)
		}
	}

	current, saveErr := mutateUserAlerts(username, cfg, alertEdit{}, func(current *UserAlertConfig) error {
		for i := range current.Schedules {
			if current.Schedules[i].ID == sched.ID && current.Schedules[i].Revision == sched.Revision {
				current.Schedules[i].LastRun = time.Now().Format(time.RFC3339)
				current.Schedules[i].LastResult = resultMsg
				return nil
			}
		}
		return errAlertSettingsChanged
	})
	if saveErr != nil {
		log.Printf("Scheduler: state not saved for %s: %v", username, saveErr)
		return
	}
	// Send with the settings as they are now, so an edit during the scan does not
	// drop this alert when it is still valid. Later relevant edits cancel it.
	cfg = current
	cfg.sendScheduleID, cfg.sendScheduleRevision = sched.ID, sched.Revision

	if len(jobs) > 0 {
		if err != nil {
			sched.Name += " (incomplete scan: " + err.Error() + ")"
		}
		if err := sendOwnedTelegramJobAlert(username, cfg, sched.Name, jobs); err != nil {
			log.Printf("Scheduler: failed to send alert to %s: %v", username, err)
		} else {
			log.Printf("Scheduler: sent %d jobs to %s for '%s'", len(jobs), username, sched.Name)
		}
	} else if sched.NotifyEmpty && err == nil {
		noResultMsg := fmt.Sprintf("📋 *SalarySleuth Schedule*\n\n*%s*\n\nNo new jobs found this scan\\.\n\n📅 %s",
			escapeMarkdown(sched.Name),
			escapeMarkdown(time.Now().Format("Jan 2, 2006 3:04 PM")))
		_ = sendOwnedTelegramNotification(username, cfg, noResultMsg)
	}
}

var scheduledScan sync.Mutex // One at a time, so LinkedIn isn't rushed.

func runScheduledDefaultScan() ([]Job, error) {
	scheduledScan.Lock()
	defer scheduledScan.Unlock()
	jobs, err := runSalarySleuthWithContext(withScope(context.Background(), scanScope{refresh: true, days: refreshDays}), config.Description, config.Pages)
	return alertable(filterSecurityJobs(jobs)), err
}

func runScheduledCustomScan(query string) ([]Job, error) {
	scheduledScan.Lock()
	defer scheduledScan.Unlock()
	jobs, err := runSalarySleuthWithContext(context.Background(), query, config.Pages)
	return alertable(jobs), err
}
