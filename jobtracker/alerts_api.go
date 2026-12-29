package main

import (
	"encoding/json"
	"errors"
	"net/http"
	"time"
)

func handleAlertsConfig(w http.ResponseWriter, r *http.Request) {
	username := r.Header.Get("X-Auth-User")
	w.Header().Set("Content-Type", "application/json")

	if r.Method == http.MethodGet {
		cfg, ok := loadRequestAlerts(w, r)
		if !ok {
			return
		}
		safe := map[string]interface{}{
			"telegram": map[string]interface{}{
				"enabled":    cfg.Telegram.Enabled,
				"has_token":  cfg.Telegram.BotToken != "",
				"has_chatid": cfg.Telegram.ChatID != "",
				"verified":   cfg.Telegram.Verified,
			},
			"schedules": cfg.Schedules,
		}
		json.NewEncoder(w).Encode(safe)
		return
	}

	if r.Method == http.MethodPost {
		var req struct {
			BotToken string `json:"bot_token"`
			ChatID   string `json:"chat_id"`
			Enabled  bool   `json:"enabled"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			http.Error(w, "Invalid request", http.StatusBadRequest)
			return
		}

		cfg, ok := loadRequestAlerts(w, r)
		if !ok {
			return
		}
		_, err := mutateUserAlerts(username, cfg, alertEdit{telegram: true}, func(current *UserAlertConfig) error {
			if req.BotToken != "" {
				current.Telegram.BotToken = req.BotToken
			}
			if req.ChatID != "" {
				current.Telegram.ChatID = req.ChatID
			}
			current.Telegram.Enabled = req.Enabled
			current.Telegram.Verified = false
			return nil
		})
		if err != nil {
			alertMutationError(w, err)
			return
		}
		json.NewEncoder(w).Encode(map[string]interface{}{"success": true})
		return
	}

	http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
}

func handleTestTelegram(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}

	username := r.Header.Get("X-Auth-User")
	cfg, ok := loadRequestAlerts(w, r)
	if !ok {
		return
	}

	if cfg.Telegram.BotToken == "" || cfg.Telegram.ChatID == "" {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusBadRequest)
		json.NewEncoder(w).Encode(map[string]string{"error": "Bot token and Chat ID are required"})
		return
	}

	testMsg := "🧪 *SalarySleuth Test*\n\nTelegram integration is working\\! You will receive job alerts here\\."
	sendErr := sendCurrentAlert(username, cfg, testMsg, true)

	w.Header().Set("Content-Type", "application/json")
	// Verifying keeps the destination, so it cancels nothing.
	_, err := mutateUserAlerts(username, cfg, alertEdit{}, func(current *UserAlertConfig) error {
		if current.Revision != cfg.Revision {
			return errAlertSettingsChanged
		}
		if sendErr != nil {
			return &alertHTTPError{http.StatusBadRequest, "Test failed; check Telegram settings and try again"}
		}
		current.Telegram.Verified = true
		current.Telegram.Enabled = true
		return nil
	})
	if err != nil {
		alertMutationError(w, err)
		return
	}

	json.NewEncoder(w).Encode(map[string]interface{}{"success": true, "message": "Test message sent! Check your Telegram."})
}

func handleSchedules(w http.ResponseWriter, r *http.Request) {
	username := r.Header.Get("X-Auth-User")
	w.Header().Set("Content-Type", "application/json")

	if r.Method == http.MethodGet {
		cfg, ok := loadRequestAlerts(w, r)
		if !ok {
			return
		}
		json.NewEncoder(w).Encode(cfg.Schedules)
		return
	}

	if r.Method == http.MethodPost {
		var sched ScheduledScan
		if err := json.NewDecoder(r.Body).Decode(&sched); err != nil {
			http.Error(w, "Invalid request", http.StatusBadRequest)
			return
		}

		if sched.Name == "" {
			w.WriteHeader(http.StatusBadRequest)
			json.NewEncoder(w).Encode(map[string]string{"error": "Schedule name is required"})
			return
		}
		if sched.Type == "custom" && sched.Query == "" {
			w.WriteHeader(http.StatusBadRequest)
			json.NewEncoder(w).Encode(map[string]string{"error": "Search query is required for custom scans"})
			return
		}
		if sched.Hour < 0 || sched.Hour > 23 || sched.Minute < 0 || sched.Minute > 59 {
			w.WriteHeader(http.StatusBadRequest)
			json.NewEncoder(w).Encode(map[string]string{"error": "Invalid time"})
			return
		}

		cfg, ok := loadRequestAlerts(w, r)
		if !ok {
			return
		}

		cfg, err := mutateUserAlerts(username, cfg, alertEdit{scheduleID: sched.ID}, func(current *UserAlertConfig) error {
			if !current.Telegram.Verified {
				return &alertHTTPError{http.StatusBadRequest, "Configure and verify Telegram first"}
			}
			if sched.ID == "" && len(current.Schedules) >= 10 {
				return &alertHTTPError{http.StatusBadRequest, "Maximum 10 schedules allowed"}
			}
			sched.Revision = generateEntryID()
			if sched.ID == "" {
				sched.ID = generateEntryID()
				sched.CreatedAt = time.Now().Format(time.RFC3339)
				sched.Enabled = true
				current.Schedules = append(current.Schedules, sched)
			} else {
				found := false
				for i, s := range current.Schedules {
					if s.ID == sched.ID {
						sched.CreatedAt = s.CreatedAt
						sched.LastRun = s.LastRun
						sched.LastResult = s.LastResult
						current.Schedules[i] = sched
						found = true
						break
					}
				}
				if !found {
					return &alertHTTPError{http.StatusNotFound, "Schedule not found"}
				}
			}

			return nil
		})
		if err != nil {
			alertMutationError(w, err)
			return
		}

		json.NewEncoder(w).Encode(map[string]interface{}{"success": true, "schedules": cfg.Schedules})
		return
	}

	http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
}

func handleDeleteSchedule(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}

	username := r.Header.Get("X-Auth-User")
	var req struct {
		ID string `json:"id"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil || req.ID == "" {
		http.Error(w, "Invalid request", http.StatusBadRequest)
		return
	}

	cfg, ok := loadRequestAlerts(w, r)
	if !ok {
		return
	}
	cfg, err := mutateUserAlerts(username, cfg, alertEdit{scheduleID: req.ID}, func(current *UserAlertConfig) error {
		newSchedules := make([]ScheduledScan, 0)
		for _, s := range current.Schedules {
			if s.ID != req.ID {
				newSchedules = append(newSchedules, s)
			}
		}
		current.Schedules = newSchedules
		return nil
	})

	w.Header().Set("Content-Type", "application/json")
	if err != nil {
		alertMutationError(w, err)
		return
	}
	json.NewEncoder(w).Encode(map[string]interface{}{"success": true, "schedules": cfg.Schedules})
}

type alertHTTPError struct {
	status  int
	message string
}

func (e *alertHTTPError) Error() string { return e.message }

func alertMutationError(w http.ResponseWriter, err error) {
	var client *alertHTTPError
	switch {
	case errors.Is(err, errAlertSettingsChanged):
		jsonError(w, errAlertSettingsChanged.Error(), http.StatusConflict)
	case errors.As(err, &client):
		jsonError(w, client.message, client.status)
	default:
		jsonError(w, "Cannot save alert settings; check file access and try again", http.StatusInternalServerError)
	}
}
