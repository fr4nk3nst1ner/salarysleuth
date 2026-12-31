package main

import (
	"cmp"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"
)

// The page comes with the roles it shows first. The browser fetches the whole
// list next, and keeps it until it changes.
const (
	firstRoles      = 24 // As in list.js.
	mainListAddress = "/api/main-list"
	mainListMaxAge  = 10 * time.Minute // Some facts depend on the day.
)

type pageList struct {
	made    time.Time
	source  pageListSource
	updated time.Time
	version string
	jobs    []byte // Every job, as JSON.
	first   []byte // A firstList, as JSON.
	err     error  // The saved jobs couldn't be read.
}

// pageListSource is what a list was made from.
type pageListSource struct {
	file     string
	modified time.Time
	size     int64
	config   *AppConfig
	site     *publicSite
}

type firstList struct {
	Jobs    []TaggedJob `json:"jobs"`
	Showing int         `json:"showing"` // Roles with no filter chosen.
	Total   int         `json:"total"`
	Sources []string    `json:"sources"`
	Address string      `json:"address"` // Of the whole list.
}

var mainListCache struct {
	sync.Mutex
	list *pageList
}

// currentMainList makes the list again only when something in it can have changed.
func currentMainList(r *http.Request, cfg *AppConfig) *pageList {
	mainListCache.Lock() // Visitors who come at once wait for one list.
	defer mainListCache.Unlock()
	source := pageListSource{file: filepath.Join(config.DataDir, "jobs.json"), config: cfg, site: publicPages.Load()}
	info, err := os.Stat(source.file) // Before reading, so a change meanwhile is noticed.
	if err == nil {
		source.modified, source.size = info.ModTime(), info.Size()
	}
	if list := mainListCache.list; err == nil && list != nil && list.source == source && time.Since(list.made) < mainListMaxAge {
		return list
	}
	stored := storageSpan(r.Context(), "read saved jobs list")
	store, readErr := readJobStore()
	stored()
	if readErr != nil {
		log.Print(readErr)
		store = JobStore{}
	}
	list := newPageList(store, cfg)
	list.source, list.err = source, readErr
	if err == nil && readErr == nil {
		mainListCache.list = list
	}
	return list
}

func newPageList(store JobStore, cfg *AppConfig) *pageList {
	slices.SortStableFunc(store.Jobs, func(a, b Job) int { return b.FirstSeen.Compare(a.FirstSeen) })
	jobs := addPageFacts(rankPay(dropRepeats(TagJobs(store.Jobs, cfg)), true))
	if jobs == nil {
		jobs = []TaggedJob{}
	}
	list := &pageList{made: time.Now(), updated: store.LastUpdated}
	list.jobs, _ = json.Marshal(jobs)
	sum := sha256.Sum256(list.jobs)
	list.version = hex.EncodeToString(sum[:8])
	first := firstOf(jobs)
	first.Address = mainListAddress + "?v=" + list.version
	list.first, _ = json.Marshal(first)
	return list
}

// firstOf picks what the page shows with no filter chosen: the best paid roles,
// each with all its listings. applyFilters in list.js does the same.
func firstOf(jobs []TaggedJob) firstList {
	first := firstList{Jobs: []TaggedJob{}, Sources: []string{}}
	total := make(map[string]bool)
	var shown []TaggedJob
	for _, job := range jobs {
		if source := job.Job.Source; source != "" && !slices.Contains(first.Sources, source) {
			first.Sources = append(first.Sources, source)
		}
		if job.Job.International {
			continue
		}
		total[cardKey(job.Job)] = true
		if !job.Tags.IsExcluded {
			shown = append(shown, job)
		}
	}
	slices.Sort(first.Sources)
	slices.SortStableFunc(shown, func(a, b TaggedJob) int {
		return cmp.Or(cmp.Compare(b.Tags.PayHigh, a.Tags.PayHigh), cmp.Compare(b.Tags.PayLow, a.Tags.PayLow))
	})
	roles := make(map[string]bool) // Whether each role is among the first.
	for _, job := range shown {
		key := cardKey(job.Job)
		isFirst, known := roles[key]
		if !known {
			isFirst = len(roles) < firstRoles
			roles[key] = isFirst
		}
		if isFirst {
			first.Jobs = append(first.Jobs, job)
		}
	}
	first.Showing, first.Total = len(roles), len(total)
	return first
}

// cardKey is the same for listings that share a card, as in groupJobs in list.js.
func cardKey(job Job) string {
	words := func(text string) string {
		return strings.TrimSpace(notWords.ReplaceAllString(strings.ToLower(text), " "))
	}
	key := words(job.Company) + "|" + words(job.Title)
	if key == "|" {
		return "id|" + job.ID
	}
	return key
}

func handleMainList(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}
	if _, wait, _ := publicUsage.take(time.Now(), addressRules("main list", clientAddress(r), 60, time.Minute)); wait > 0 {
		w.Header().Set("Retry-After", "60")
		jsonError(w, "Too many requests. Try again in a minute.", http.StatusTooManyRequests)
		return
	}
	cfg, _ := LoadConfig()
	list := currentMainList(r, cfg)
	// The address names one version. A page made just before a change gets the new
	// list, which mustn't be kept under the old name.
	if r.URL.Query().Get("v") == list.version {
		w.Header().Set("Cache-Control", "private, max-age=604800, immutable")
	} else {
		w.Header().Set("Cache-Control", "no-store")
	}
	w.Header().Set("Content-Type", "application/json")
	writeShared(w, list.jobs)
}
