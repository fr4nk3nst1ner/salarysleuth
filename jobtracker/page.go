package main

import (
	"embed"
	"encoding/json"
	"net/http"
	"sort"
	"strings"
	"time"
)

// The page's HTML, styles and scripts live in page/ and are built into the
// program. The scripts share one scope and run in this order.
//
//go:embed page
var pageFiles embed.FS

var pageScripts = []string{
	"list.js",
	"pay.js",
	"common.js",
	"open.js",
	"toast.js",
	"refresh.js",
	"account.js",
	"search.js",
	"saved.js",
	"offers.js",
	"profile.js",
	"admin.js",
	"history.js",
	"alerts.js",
	"finish.js",
}

var (
	indexPageHTML = buildIndexPage()
	loginPageHTML = pageFile("login.html")
)

func pageFile(name string) string {
	data, err := pageFiles.ReadFile("page/" + name)
	if err != nil {
		panic(err) // Built in, so only a wrong name can cause this.
	}
	return string(data)
}

func buildIndexPage() string {
	var script strings.Builder
	for _, name := range pageScripts {
		script.WriteString(pageFile(name) + "\n")
	}
	return strings.NewReplacer("{{STYLE}}", pageFile("style.css"), "{{SCRIPT}}", script.String()).Replace(pageFile("index.html"))
}

func handleIndex(w http.ResponseWriter, r *http.Request) {
	if strings.HasPrefix(r.URL.Path, "/style-") {
		handlePublicStyle(w, r) // A page made before an update asks for the old one.
		return
	}
	stored := storageSpan(r.Context(), "read saved jobs list")
	store := loadJobStore()
	stored()
	cfg, _ := LoadConfig()

	// Sort jobs by FirstSeen (newest first)
	sort.Slice(store.Jobs, func(i, j int) bool {
		return store.Jobs[i].FirstSeen.After(store.Jobs[j].FirstSeen)
	})

	// Tag all jobs
	taggedJobs := addPageFacts(rankPay(dropRepeats(TagJobs(store.Jobs, cfg)), true))

	w.Header().Set("Content-Type", "text/html; charset=utf-8")

	html := generateInteractiveHTML(taggedJobs, store.LastUpdated, cfg)
	w.Write([]byte(html))
}

func generateInteractiveHTML(jobs []TaggedJob, lastUpdated time.Time, cfg *AppConfig) string {
	if jobs == nil {
		jobs = []TaggedJob{}
	}
	// Convert jobs to JSON for JavaScript
	jobsJSON, _ := json.Marshal(jobs)
	configJSON, _ := json.Marshal(sanitizeConfigForPublic(cfg))
	statesJSON, _ := json.Marshal(stateCodes)

	lastUpdatedStr := "Never"
	if !lastUpdated.IsZero() {
		lastUpdatedStr = lastUpdated.Format("January 2, 2006 at 3:04 PM")
	}

	jobsStr := string(jobsJSON)
	configStr := string(configJSON)

	// One pass, so text inside a job that looks like a placeholder stays text.
	return strings.NewReplacer("{{LAST_UPDATED}}", lastUpdatedStr, "{{ALL_JOBS}}", jobsStr, "{{APP_CONFIG}}", configStr, "{{STATE_NAMES}}", string(statesJSON)).Replace(indexPageHTML)
}
