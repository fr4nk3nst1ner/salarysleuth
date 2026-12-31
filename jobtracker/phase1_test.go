package main

import (
	"context"
	"gopkg.in/yaml.v3"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func phase1Data(t *testing.T) {
	t.Helper()
	previous := config
	config = Config{DataDir: t.TempDir(), Pages: 1}
	t.Cleanup(func() { config = previous })
	t.Setenv("WEB_OPEN_MODE", "false")
	t.Setenv("WEB_USERNAME", "")
	t.Setenv("WEB_PASSWORD", "")
}

func TestPhase1NoImplicitAdmin(t *testing.T) {
	for _, state := range []string{"missing", "malformed", "unreadable", "empty"} {
		t.Run(state, func(t *testing.T) {
			phase1Data(t)
			switch state {
			case "malformed":
				os.WriteFile(userStoreFile(), []byte("{"), 0600)
			case "unreadable":
				os.Mkdir(userStoreFile(), 0700)
			case "empty":
				os.WriteFile(userStoreFile(), []byte(`{"users":{}}`), 0600)
			}
			for _, middleware := range []func(http.HandlerFunc) http.HandlerFunc{requireAuth, requireAdmin} {
				response := httptest.NewRecorder()
				middleware(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(204) })(response, httptest.NewRequest("GET", "/", nil))
				if response.Code < 400 {
					t.Fatalf("%s storage granted access: %d", state, response.Code)
				}
			}
			response := httptest.NewRecorder()
			handleAuthCheck(response, httptest.NewRequest("GET", "/api/auth/check", nil))
			if strings.Contains(response.Body.String(), `"authenticated":true`) {
				t.Fatal("auth check claims anonymous authentication")
			}
		})
	}
}

func TestPhase1PublicConfiguration(t *testing.T) {
	phase1Data(t)
	var cfg AppConfig
	if err := yaml.Unmarshal([]byte("telegram:\n  bot_token: synthetic-private-token\n  chat_id: synthetic-private-chat\n"), &cfg); err != nil {
		t.Fatal(err)
	}
	old := appConfig
	appConfig = &cfg
	t.Cleanup(func() { appConfig = old })
	page := generateInteractiveHTML(newPageList(JobStore{}, &cfg), &cfg)
	response := httptest.NewRecorder()
	handleAPIJobs(response, httptest.NewRequest("GET", "/api/jobs", nil))
	for _, value := range []string{cfg.Telegram.BotToken, cfg.Telegram.ChatID} {
		if strings.Contains(page, value) || strings.Contains(response.Body.String(), value) {
			t.Fatal("private YAML configuration reached public output")
		}
	}
}

func TestPhase1FailedSourcesReportFailure(t *testing.T) {
	phase1Data(t)
	t.Setenv("SALARYSLEUTH_BIN", "/usr/bin/false")
	if jobs, err := runScheduledCustomScan("synthetic"); err == nil || len(jobs) != 0 {
		t.Fatal("all failed sources must report failure")
	}
	if _, err := runSalarySleuthWithContext(context.Background(), "synthetic", 1); err == nil {
		t.Fatal("expected failed scan")
	}
}

func TestPhase1UnqualifiedEmptyScanPreservesJobs(t *testing.T) {
	phase1Data(t)
	before := JobStore{Jobs: []Job{{ID: "saved", Company: "Example", Source: "linkedin"}}}
	_, after := processJobs(nil, before)
	if len(after.Jobs) != 1 {
		t.Fatal("empty input without successful source coverage erased saved jobs")
	}
	if err := os.WriteFile(filepath.Join(config.DataDir, "jobs.json"), []byte(`{"jobs":[{"id":"legacy","company":"Example"}]}`), 0600); err != nil {
		t.Fatal(err)
	}
	if len(loadJobStore().Jobs) != 1 {
		t.Fatal("legacy jobs.json did not load")
	}
}
