package main

import (
	"embed"
	"encoding/json"
	"net/http"
	"strings"
)

// The page's HTML, styles and scripts live in page/ and are built into the
// program. The scripts share one scope and run in this order.
//
//go:embed page
var pageFiles embed.FS

var pageScripts = []string{
	"list.js",
	"pay.js",
	"insights.js",
	"tailor.js",
	"changes.js",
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
	return strings.NewReplacer("{{STYLE}}", pageFile("style.css"), "{{SCRIPT}}", strings.Replace(script.String(), "{{RESUME_READER}}", resumeReaderAddress+resumeReaderVersion+"/reader.mjs", 1)).Replace(pageFile("index.html"))
}

func handleIndex(w http.ResponseWriter, r *http.Request) {
	if strings.HasPrefix(r.URL.Path, "/style-") {
		handlePublicStyle(w, r) // A page made before an update asks for the old one.
		return
	}
	cfg, _ := LoadConfig()
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Write([]byte(generateInteractiveHTML(currentMainList(r, cfg), cfg)))
}

func generateInteractiveHTML(list *pageList, cfg *AppConfig) string {
	configJSON, _ := json.Marshal(sanitizeConfigForPublic(cfg))
	statesJSON, _ := json.Marshal(stateCodes)

	lastUpdatedStr := "Never"
	if !list.updated.IsZero() {
		lastUpdatedStr = list.updated.Format("January 2, 2006 at 3:04 PM")
	}

	// One pass, so text inside a job that looks like a placeholder stays text.
	return strings.NewReplacer("{{LAST_UPDATED}}", lastUpdatedStr, "{{FIRST_LIST}}", string(list.first), "{{LIST_ADDRESS}}", mainListAddress+"?v="+list.version, "{{APP_CONFIG}}", string(configJSON), "{{STATE_NAMES}}", string(statesJSON)).Replace(indexPageHTML)
}
