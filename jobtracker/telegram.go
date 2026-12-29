package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"log"
	"net/http"
	"strings"
	"time"

	"github.com/fr4nk3nst1ner/salarysleuth/jobtracker/internal/trace"
)

// TelegramMessage represents a message to send via Telegram
type TelegramMessage struct {
	ChatID    string `json:"chat_id"`
	Text      string `json:"text"`
	ParseMode string `json:"parse_mode"`
}

// sendTelegramNotifications sends notifications for new jobs
func sendTelegramNotifications(newJobs []Job) {
	if config.TelegramBotToken == "" || config.TelegramChatID == "" {
		log.Println("Telegram credentials not configured, skipping notifications")
		return
	}

	// Build a consolidated message to avoid rate limits
	var sb strings.Builder
	sb.WriteString(fmt.Sprintf("🎯 *SalarySleuth Alert*\n\n"))
	sb.WriteString(fmt.Sprintf("Found *%d new* offensive security job\\(s\\)\\!\n\n", len(newJobs)))
	sb.WriteString("━━━━━━━━━━━━━━━━━━━━\n\n")

	// Group jobs (max 10 per message to avoid Telegram message length limits)
	batchSize := 10
	for i := 0; i < len(newJobs); i += batchSize {
		end := i + batchSize
		if end > len(newJobs) {
			end = len(newJobs)
		}
		batch := newJobs[i:end]

		var batchMsg strings.Builder
		if i == 0 {
			batchMsg.WriteString(fmt.Sprintf("🎯 *SalarySleuth Alert*\n\n"))
			batchMsg.WriteString(fmt.Sprintf("Found *%d new* offensive security job\\(s\\)\\!\n\n", len(newJobs)))
			batchMsg.WriteString("━━━━━━━━━━━━━━━━━━━━\n\n")
		}

		for j, job := range batch {
			batchMsg.WriteString(fmt.Sprintf("*%d\\.* %s\n", i+j+1, escapeMarkdown(job.Title)))
			batchMsg.WriteString(fmt.Sprintf("   🏢 %s\n", escapeMarkdown(job.Company)))
			if job.Location != "" {
				batchMsg.WriteString(fmt.Sprintf("   📍 %s\n", escapeMarkdown(job.Location)))
			}
			batchMsg.WriteString(fmt.Sprintf("   🔗 [Apply](%s)\n\n", job.URL))
		}

		if end == len(newJobs) {
			batchMsg.WriteString("━━━━━━━━━━━━━━━━━━━━\n")
			batchMsg.WriteString(fmt.Sprintf("📅 %s", escapeMarkdown(time.Now().Format("Jan 2, 2006 3:04 PM"))))
		}

		if err := sendTelegramMessage(batchMsg.String()); err != nil {
			log.Printf("Failed to send batch notification: %v", err)
		}

		// Rate limit between batches
		if end < len(newJobs) {
			time.Sleep(2 * time.Second)
		}
	}
}

func formatJobMessage(job Job) string {
	var sb strings.Builder

	// Company and title
	sb.WriteString(fmt.Sprintf("🏢 *%s*\n", escapeMarkdown(job.Company)))
	sb.WriteString(fmt.Sprintf("💼 %s\n", escapeMarkdown(job.Title)))

	// Location
	if job.Location != "" {
		sb.WriteString(fmt.Sprintf("📍 %s\n", escapeMarkdown(job.Location)))
	}

	// Salary info
	if job.SalaryRange != "" && job.SalaryRange != noPay {
		sb.WriteString(fmt.Sprintf("💰 %s\n", escapeMarkdown(job.SalaryRange)))
	} else if job.LevelSalary != "" && job.LevelSalary != "No Data" {
		sb.WriteString(fmt.Sprintf("💰 %s\n", escapeMarkdown(job.LevelSalary)))
	}

	// Source
	sb.WriteString(fmt.Sprintf("📊 Source: %s\n", escapeMarkdown(job.Source)))

	// URL - Telegram supports clickable links
	sb.WriteString(fmt.Sprintf("\n🔗 [Apply Here](%s)", job.URL))

	return sb.String()
}

func escapeMarkdown(text string) string {
	// Escape special characters for Telegram Markdown
	replacer := strings.NewReplacer(
		"_", "\\_",
		"*", "\\*",
		"[", "\\[",
		"]", "\\]",
		"(", "\\(",
		")", "\\)",
		"~", "\\~",
		"`", "\\`",
		">", "\\>",
		"#", "\\#",
		"+", "\\+",
		"-", "\\-",
		"=", "\\=",
		"|", "\\|",
		"{", "\\{",
		"}", "\\}",
		".", "\\.",
		"!", "\\!",
	)
	return replacer.Replace(text)
}

func sendTelegramMessage(text string) error {
	return sendTelegramMessageWithCreds(config.TelegramBotToken, config.TelegramChatID, text)
}

var telegramHTTPClient = &http.Client{Timeout: 30 * time.Second}

func sendTelegramMessageWithCreds(botToken, chatID, text string) error {
	return sendTelegramMessageWithContext(context.Background(), botToken, chatID, text)
}

func sendTelegramMessageWithContext(ctx context.Context, botToken, chatID, text string) error {
	url := fmt.Sprintf("https://api.telegram.org/bot%s/sendMessage", botToken)

	msg := TelegramMessage{
		ChatID:    chatID,
		Text:      text,
		ParseMode: "MarkdownV2",
	}

	jsonData, err := json.Marshal(msg)
	if err != nil {
		return fmt.Errorf("failed to marshal message: %v", err)
	}

	post := func(data []byte) (*http.Response, error) {
		// Cancellation is registered atomically with settings validation. Keep it
		// on every request so an acknowledged edit also prevents a late fallback.
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		req, err := http.NewRequestWithContext(ctx, http.MethodPost, url, bytes.NewReader(data))
		if err != nil {
			return nil, err
		}
		req.Header.Set("Content-Type", "application/json")
		// The address holds the bot token, so it stays out of the span.
		_, span := trace.Start(ctx, trace.Client, "Telegram message")
		span.Set("server.address", "api.telegram.org")
		resp, err := telegramHTTPClient.Do(req)
		if err != nil {
			span.End("request failed")
			return nil, err
		}
		span.Set("http.response.status_code", resp.StatusCode)
		if resp.StatusCode >= 400 {
			span.End(resp.Status)
		}
		span.End("")
		return resp, nil
	}
	resp, err := post(jsonData)
	if err != nil {
		return fmt.Errorf("failed to send Telegram request")
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		msg.ParseMode = ""
		msg.Text = stripMarkdown(text)
		jsonData, _ = json.Marshal(msg)
		resp2, err := post(jsonData)
		if err != nil {
			return fmt.Errorf("failed to retry Telegram request")
		}
		defer resp2.Body.Close()
		if resp2.StatusCode != http.StatusOK {
			return fmt.Errorf("telegram API returned status: %d", resp2.StatusCode)
		}
	}

	return nil
}

func stripMarkdown(text string) string {
	// Remove markdown formatting for plain text fallback
	replacer := strings.NewReplacer(
		"*", "",
		"_", "",
		"`", "",
		"[", "",
		"]", "",
	)
	// Also handle links
	text = replacer.Replace(text)
	return text
}

// SendTestMessage sends a test message to verify Telegram configuration
func SendTestMessage() error {
	msg := "🧪 *SalarySleuth Test*\n\nTelegram integration is working correctly\\!"
	return sendTelegramMessage(msg)
}
