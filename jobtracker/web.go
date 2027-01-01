package main

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"log"
	"net/http"
	"slices"
	"time"
)

func startWebServer() {
	seedAdminUser()
	startSessionCleanup()
	ensureAlertsDir()
	runHistoryCleanup()
	startScheduler()
	startEmailAlerts()
	startScanWatch()
	startPayHistory()
	startUsageCounts()
	startClaude()
	startOllama()
	startPublicPages()
	go readPayInBackground(payPause())

	// Public endpoints
	http.HandleFunc("/health", handleHealth)
	http.HandleFunc("/", handleIndex)
	http.HandleFunc("/company/", handlePublicPage)
	http.HandleFunc("/companies", handlePublicPage)
	http.HandleFunc("/companies/", handlePublicPage)
	http.HandleFunc("/pay", handlePublicPage)
	http.HandleFunc("/pay/", handlePublicPage)
	http.HandleFunc("/resume", handleResumeLink)
	http.HandleFunc(publicStylePath, handlePublicStyle)
	http.HandleFunc("/feed.xml", handleFeed)
	http.HandleFunc("/robots.txt", handleRobots)
	http.HandleFunc("/sitemap.xml", handleSitemap)
	http.HandleFunc("/api/lists/", handleReadyList)
	http.HandleFunc(mainListAddress, handleMainList)
	http.HandleFunc("/api/count", handleCount)
	http.HandleFunc("/api/refresh/status", handleRefreshStatus)
	http.HandleFunc("/api/auth/register", handleRegister)
	http.HandleFunc("/api/auth/check", handleAuthCheck)
	http.HandleFunc("/login", handleLoginPage)
	http.HandleFunc("/api/auth/login", handleLoginAPI)
	http.HandleFunc("/logout", handleLogout)
	http.HandleFunc("/api/auth/reset", handleResetPassword)

	// Authenticated endpoints (any role)
	http.HandleFunc("/api/jobs", requireAuth(handleAPIJobs))
	http.HandleFunc("/api/search", allowGuest(handleCustomSearch))
	http.HandleFunc("/api/search/status", allowGuest(handleSearchStatus))
	http.HandleFunc("/api/search/cancel", allowGuest(handleCancelSearch))
	http.HandleFunc("/api/history", requireAuth(limitWrites(handleHistory)))
	http.HandleFunc("/api/history/results/", requireAuth(handleHistoryResults))
	http.HandleFunc("/api/history/clear", requireAuth(handleClearHistory))
	http.HandleFunc("/api/account", requireAuth(limitWrites(handleAccount)))
	http.HandleFunc("/api/saved", requireAuth(limitWrites(handleSavedJobs)))
	http.HandleFunc("/api/profile", requireAuth(limitWrites(handleProfile)))
	http.HandleFunc("/api/profile/matches", requireAuth(limitWrites(handleProfileMatches)))
	http.HandleFunc("/api/resume/feedback", requireAuth(handleResumeFeedback))
	http.HandleFunc("/api/saved/position", requireAuth(handleOfferPosition))
	http.HandleFunc("/api/saved/message", requireAuth(handleOfferMessage))
	http.HandleFunc("/api/alerts/email", requireAuth(limitWrites(handleEmailAlerts)))
	http.HandleFunc("/api/alerts/latest", handleLatestAlert)
	http.HandleFunc("/worker.js", handleWorker)
	http.HandleFunc(resumeReaderAddress, handleResumeReader)
	http.HandleFunc("/manifest.webmanifest", handleManifest)
	http.HandleFunc("/email/stop", handleStopEmail)
	http.HandleFunc("/api/alerts/config", requireInvited(handleAlertsConfig))
	http.HandleFunc("/api/alerts/telegram/test", requireInvited(handleTestTelegram))
	http.HandleFunc("/api/alerts/schedules", requireInvited(handleSchedules))
	http.HandleFunc("/api/alerts/schedules/delete", requireInvited(handleDeleteSchedule))

	// Admin-only endpoints
	http.HandleFunc("/api/refresh", requireAdmin(handleRefresh))
	http.HandleFunc("/api/admin/tokens", requireAdmin(handleAdminTokens))
	http.HandleFunc("/api/admin/users", requireAdmin(handleAdminUsers))
	http.HandleFunc("/api/admin/sources", requireAdmin(handleAdminSources))
	http.HandleFunc("/api/admin/usage", requireAdmin(handleAdminUsage))
	http.HandleFunc("/api/admin/history", requireAdmin(handleAdminHistory))

	addr := webListenAddress()

	if mode := authenticationMode(); mode == "setup" || mode == "unavailable" {
		log.Printf("Tracker access is %s: set WEB_USERNAME/WEB_PASSWORD for first setup or restore damaged users.json; listening at %s", mode, addr)
	} else if isAuthEnabled() {
		log.Printf("Web server listening at %s", addr)
		log.Printf("  Main page: Public (read-only)")
		log.Printf("  New searches: open to visitors: %t; sign-up without an invitation: %t", publicSearchEnabled(), openSignupEnabled())
		log.Printf("  Refresh/Admin: Admin users only")
	} else {
		log.Printf("Web server listening at %s (explicit WEB_OPEN_MODE; all features available without login)", addr)
	}

	log.Fatal(newServer(addr, traceRequests(http.DefaultServeMux)).ListenAndServe())
}

func handleHealth(w http.ResponseWriter, r *http.Request) {
	w.WriteHeader(http.StatusOK)
	w.Write([]byte("OK"))
}

// sanitizeConfigForPublic removes sensitive filtering logic from config
// Only returns display names and structure needed for the frontend
func sanitizeConfigForPublic(cfg *AppConfig) map[string]interface{} {
	if cfg == nil {
		cfg = getDefaultConfig()
	}
	sanitized := make(map[string]interface{})

	// Only include filter display information, not the actual keywords/logic
	filters := make(map[string]interface{})

	if cfg.Filters.Categories != nil {
		categories := make(map[string]interface{})
		for id, cat := range cfg.Filters.Categories {
			categories[id] = map[string]string{
				"DisplayName": cat.DisplayName,
			}
		}
		filters["Categories"] = categories
	}

	if cfg.Filters.Levels != nil {
		levels := make(map[string]interface{})
		for id, level := range cfg.Filters.Levels {
			levels[id] = map[string]string{
				"DisplayName": level.DisplayName,
			}
		}
		filters["Levels"] = levels
	}

	if cfg.Filters.Certifications != nil {
		certs := make(map[string]interface{})
		for id, cert := range cfg.Filters.Certifications {
			certs[id] = map[string]string{
				"DisplayName": cert.DisplayName,
			}
		}
		filters["Certifications"] = certs
	}

	sanitized["Filters"] = filters

	// Include display settings (safe to expose)
	sanitized["Display"] = cfg.Display

	return sanitized
}

func handleAPIJobs(w http.ResponseWriter, r *http.Request) {
	if _, stopped := tooManyTries(w, []usageRule{{"all-jobs:" + r.Header.Get("X-Auth-User"), 30, time.Minute}}); stopped {
		return
	}
	cfg, err := LoadConfig()
	if err != nil {
		http.Error(w, "Configuration invalid; check config.yaml", http.StatusServiceUnavailable)
		return
	}
	list := currentMainList(r, cfg)
	if list.err != nil {
		http.Error(w, "Saved jobs unavailable; restore jobs.json before refreshing", http.StatusServiceUnavailable)
		return
	}
	updated, _ := json.Marshal(list.updated)
	settings, err := json.Marshal(sanitizeConfigForPublic(cfg)) // Only what is shown.
	if err != nil {
		http.Error(w, "Configuration invalid; check config.yaml", http.StatusServiceUnavailable)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	writeShared(w, slices.Concat([]byte(`{"last_updated":`), updated, []byte(`,"jobs":`), list.jobs, []byte(`,"config":`), settings, []byte("}")))
}

func generateEntryID() string {
	b := make([]byte, 8)
	rand.Read(b)
	return hex.EncodeToString(b)
}
