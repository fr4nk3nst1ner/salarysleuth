package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"sync"
	"time"
)

type TelegramAlertConfig struct {
	Enabled  bool   `json:"enabled"`
	BotToken string `json:"bot_token"`
	ChatID   string `json:"chat_id"`
	Verified bool   `json:"verified"`
}

type ScheduledScan struct {
	Revision    string `json:"revision,omitempty"`
	ID          string `json:"id"`
	Name        string `json:"name"`
	Type        string `json:"type"` // "default" or "custom"
	Query       string `json:"query,omitempty"`
	Schedule    string `json:"schedule"` // "daily", "weekdays", "weekly", "custom"
	Days        []int  `json:"days,omitempty"`
	Hour        int    `json:"hour"`
	Minute      int    `json:"minute"`
	Enabled     bool   `json:"enabled"`
	NotifyEmpty bool   `json:"notify_empty"`
	LastRun     string `json:"last_run,omitempty"`
	LastResult  string `json:"last_result,omitempty"`
	CreatedAt   string `json:"created_at"`
}

type UserAlertConfig struct {
	// Revision changes with the Telegram settings; each schedule has its own.
	Revision                             string              `json:"revision,omitempty"`
	Telegram                             TelegramAlertConfig `json:"telegram"`
	Schedules                            []ScheduledScan     `json:"schedules"`
	ownerCreatedAt                       time.Time
	ownerBound, ownerValid               bool
	loadErr                              error
	sendScheduleID, sendScheduleRevision string
}

var alertsMu sync.RWMutex

var errAlertSettingsChanged = errors.New("Settings changed; try again and test the current Telegram destination")

// Protected by alertsMu. Each admitted send carries cancellation all the way
// into every HTTP attempt, including fallback. An edit cancels old admissions
// before acknowledging; a send paused before HTTP cannot issue a stale request.
type alertSend struct {
	cancel     context.CancelFunc
	scheduleID string // empty for catalog alerts and Telegram tests
}

// alertEdit says what a mutation changes, so it cancels only the sends it
// affects. The zero value (a scan recording its own result) cancels none.
type alertEdit struct {
	telegram   bool   // destination or on/off: stops every send for the user
	scheduleID string // stops only this schedule's sends
}

var alertSends = make(map[string]map[*alertSend]bool)

func alertsDir() string {
	return filepath.Join(config.DataDir, "alerts")
}

func ensureAlertsDir() {
	if err := os.MkdirAll(alertsDir(), 0755); err != nil {
		log.Printf("Failed to create alerts directory: %v", err)
	}
}

func userAlertFile(username string) string {
	return filepath.Join(alertsDir(), username+".json")
}

func loadUserAlerts(username string) UserAlertConfig {
	userStoreMu.RLock()
	defer userStoreMu.RUnlock()
	alertsMu.Lock()
	defer alertsMu.Unlock()
	cfg, err := readUserAlertsUnsafe(username)
	cfg.loadErr = err
	return cfg
}

// Lock order everywhere is userStoreMu -> alertsMu; never acquire the account
// lock while holding alertsMu, and never hold alertsMu across network I/O.
func readUserAlertsUnsafe(username string) (UserAlertConfig, error) {
	var cfg UserAlertConfig
	bindAlertOwnerUnsafe(username, &cfg)
	info, err := os.Lstat(userAlertFile(username))
	if os.IsNotExist(err) {
		return cfg, nil
	}
	if err != nil {
		return cfg, fmt.Errorf("read alert settings: %w", err)
	}
	if !info.Mode().IsRegular() {
		return cfg, fmt.Errorf("alert settings must be a regular file")
	}
	// Repair the old 0644 mode even when this visit only reads existing settings.
	if err := os.Chmod(userAlertFile(username), 0600); err != nil {
		return cfg, fmt.Errorf("restrict alert settings: %w", err)
	}
	data, err := os.ReadFile(userAlertFile(username))
	if err != nil {
		return cfg, fmt.Errorf("read alert settings: %w", err)
	}
	var shape map[string]json.RawMessage
	if err := json.Unmarshal(data, &shape); err != nil {
		return cfg, fmt.Errorf("damaged alert settings")
	}
	if len(shape["telegram"]) == 0 || string(shape["telegram"]) == "null" || len(shape["schedules"]) == 0 {
		return cfg, fmt.Errorf("damaged alert settings: missing configuration")
	}
	if err := json.Unmarshal(data, &cfg); err != nil {
		return cfg, fmt.Errorf("damaged alert settings")
	}
	return cfg, nil
}

// Whole-snapshot saves are for initial setup/fixtures only. Existing bound
// snapshots use compare-and-swap; handlers/workers use mutateUserAlerts instead.
func saveUserAlerts(username string, cfg UserAlertConfig) error {
	_, err := mutateUserAlerts(username, cfg, alertEdit{telegram: true}, func(current *UserAlertConfig) error {
		if cfg.ownerBound && current.Revision != cfg.Revision {
			return errAlertSettingsChanged
		}
		*current = cfg
		return nil
	})
	return err
}

func mutateUserAlerts(username string, owner UserAlertConfig, edit alertEdit, change func(*UserAlertConfig) error) (UserAlertConfig, error) {
	userStoreMu.RLock()
	defer userStoreMu.RUnlock()
	if !alertOwnerValidUnsafe(username, owner) {
		return UserAlertConfig{}, fmt.Errorf("account no longer active")
	}
	alertsMu.Lock()
	defer alertsMu.Unlock()
	current, err := readUserAlertsUnsafe(username)
	if err != nil {
		return current, err
	}
	if err = change(&current); err != nil {
		return current, err
	}
	if edit.telegram {
		current.Revision = generateEntryID()
	}
	if err = writeUserAlertsUnsafe(username, current); err != nil {
		return current, err
	}
	// Only a saved edit cancels. Admission also needs alertsMu, so no send with
	// the old settings can start between the write and this loop.
	for send := range alertSends[username] {
		if edit.telegram || (edit.scheduleID != "" && edit.scheduleID == send.scheduleID) {
			send.cancel()
		}
	}
	return current, nil
}

var alertRename = os.Rename

func writeUserAlertsUnsafe(username string, cfg UserAlertConfig) error {
	data, err := json.MarshalIndent(cfg, "", "  ")
	if err != nil {
		return fmt.Errorf("failed to marshal alerts: %v", err)
	}
	if err := os.MkdirAll(alertsDir(), 0700); err != nil {
		return err
	}
	file, err := os.CreateTemp(alertsDir(), ".alerts-*")
	if err != nil {
		return err
	}
	defer os.Remove(file.Name())
	defer file.Close()
	if err = file.Chmod(0600); err != nil {
		return err
	}
	if _, err = file.Write(data); err != nil {
		return err
	}
	if err = file.Sync(); err != nil {
		return err
	}
	if err = file.Close(); err != nil {
		return err
	}
	return alertRename(file.Name(), userAlertFile(username))
}

func loadAllUserAlerts() map[string]UserAlertConfig {
	userStoreMu.RLock()
	defer userStoreMu.RUnlock()
	alertsMu.Lock()
	defer alertsMu.Unlock()

	result := make(map[string]UserAlertConfig)
	entries, err := os.ReadDir(alertsDir())
	if err != nil {
		if !os.IsNotExist(err) {
			log.Printf("Cannot list alert settings: %v", err)
		}
		return result
	}

	for _, entry := range entries {
		if entry.IsDir() {
			continue
		}
		name := entry.Name()
		if len(name) < 6 || name[len(name)-5:] != ".json" {
			continue
		}
		username := name[:len(name)-5]
		cfg, err := readUserAlertsUnsafe(username)
		if err != nil {
			log.Printf("Cannot load alerts for %s: %v", username, err)
			continue
		}
		if !cfg.ownerValid {
			continue
		}
		result[username] = cfg
	}
	return result
}

var telegramAlertSender = sendTelegramMessageWithContext

func sendUserTelegramNotification(tg TelegramAlertConfig, text string) error {
	if !tg.Enabled || tg.BotToken == "" || tg.ChatID == "" {
		return fmt.Errorf("telegram not configured")
	}
	return telegramAlertSender(context.Background(), tg.BotToken, tg.ChatID, text)
}

func notifySubscribedUsers(scanName string, jobs []Job) {
	allAlerts := loadAllUserAlerts()
	for username, cfg := range allAlerts {
		if cfg.Telegram.Enabled && cfg.Telegram.Verified && cfg.Telegram.BotToken != "" && cfg.Telegram.ChatID != "" {
			if err := sendOwnedTelegramJobAlert(username, cfg, scanName, jobs); err != nil {
				log.Printf("Failed to notify %s via Telegram: %v", username, err)
			} else {
				log.Printf("Sent Telegram alert to %s (%d jobs)", username, len(jobs))
			}
		}
	}
}

func sendUserTelegramJobAlert(tg TelegramAlertConfig, scanName string, jobs []Job, senders ...func(TelegramAlertConfig, string) error) error {
	send := sendUserTelegramNotification
	if len(senders) > 0 {
		send = senders[0]
	}
	if len(jobs) == 0 {
		return nil
	}

	batchSize := 10
	for i := 0; i < len(jobs); i += batchSize {
		end := i + batchSize
		if end > len(jobs) {
			end = len(jobs)
		}
		batch := jobs[i:end]

		var msg string
		if i == 0 {
			msg = fmt.Sprintf("🎯 *SalarySleuth Alert*\n\n")
			msg += fmt.Sprintf("📋 Schedule: *%s*\n", escapeMarkdown(scanName))
			msg += fmt.Sprintf("Found *%d* new job\\(s\\)\\!\n\n", len(jobs))
			msg += "━━━━━━━━━━━━━━━━━━━━\n\n"
		}

		for j, job := range batch {
			msg += fmt.Sprintf("*%d\\.* %s\n", i+j+1, escapeMarkdown(job.Title))
			msg += fmt.Sprintf("   🏢 %s\n", escapeMarkdown(job.Company))
			if job.Location != "" {
				msg += fmt.Sprintf("   📍 %s\n", escapeMarkdown(job.Location))
			}
			if job.LevelSalary != "" {
				msg += fmt.Sprintf("   💰 %s\n", escapeMarkdown(job.LevelSalary))
			} else if job.SalaryRange != "" && job.SalaryRange != "Not Available" {
				msg += fmt.Sprintf("   💰 %s\n", escapeMarkdown(job.SalaryRange))
			}
			msg += fmt.Sprintf("   🔗 [Apply](%s)\n\n", job.URL)
		}

		if end == len(jobs) {
			msg += "━━━━━━━━━━━━━━━━━━━━\n"
			msg += fmt.Sprintf("📅 %s", escapeMarkdown(time.Now().Format("Jan 2, 2006 3:04 PM")))
		}

		if err := send(tg, msg); err != nil {
			return err
		}

		if end < len(jobs) {
			time.Sleep(2 * time.Second)
		}
	}
	return nil
}
