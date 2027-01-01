package main

import (
	"encoding/json"
	"errors"
	"io/fs"
	"log"
	"maps"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"syscall"
	"time"
)

// The site counts how much it is used, never by whom: one total a day for each
// thing below. Admins and bots that say so aren't counted.
const (
	countVisits   = "visits"
	countLists    = "lists" // Ready-made lists opened.
	countOpened   = "opened"
	countSearches = "searches"
	countSaved    = "saved"
	countSignups  = "signups"
	countProfiles = "profiles"
	countPages    = "pages" // Company and pay pages, counted by the server.

	usageDaysKept  = 730
	usageSaveEvery = 10 * time.Minute
)

// What the page may report. The server counts the rest itself.
var pageCounts = map[string]bool{countVisits: true, countLists: true, countOpened: true}

type usageDay struct {
	Counts map[string]int `json:"counts"`
	From   map[string]int `json:"from,omitempty"` // Where visits came from, by the names in cameFrom.
}

type usageTotals struct {
	Days map[string]usageDay `json:"days"`
}

func usageFile() string { return filepath.Join(config.DataDir, "usage.json") }

func (t usageTotals) add(day string, more usageDay) {
	sum := t.Days[day]
	merge := func(into *map[string]int, from map[string]int) {
		if *into == nil && len(from) > 0 {
			*into = make(map[string]int)
		}
		for name, n := range from {
			(*into)[name] += n
		}
	}
	merge(&sum.Counts, more.Counts)
	merge(&sum.From, more.From)
	t.Days[day] = sum
}

// usageCounter holds what isn't in the file yet.
type usageCounter struct {
	mu      sync.Mutex
	pending usageTotals
}

var siteUsage usageCounter

func (c *usageCounter) count(now time.Time, what, from string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.pending.Days == nil {
		c.pending.Days = make(map[string]usageDay)
	}
	more := usageDay{Counts: map[string]int{what: 1}}
	if from != "" {
		more.From = map[string]int{from: 1}
	}
	c.pending.add(now.Format(time.DateOnly), more)
}

// totals is the file with what isn't in it yet.
func (c *usageCounter) totals() (usageTotals, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.totalsLocked()
}

func (c *usageCounter) totalsLocked() (usageTotals, error) {
	totals := usageTotals{Days: make(map[string]usageDay)}
	data, err := os.ReadFile(usageFile())
	if err == nil {
		err = decodeStore(data, "days", &totals)
	} else if errors.Is(err, fs.ErrNotExist) && !brokenLink(usageFile()) {
		err = nil
	}
	if err != nil {
		return totals, err
	}
	if totals.Days == nil {
		totals.Days = make(map[string]usageDay)
	}
	for day, counts := range c.pending.Days {
		totals.add(day, counts)
	}
	return totals, nil
}

// save keeps the counts for the next try when the file can't be read or written.
func (c *usageCounter) save(now time.Time) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if len(c.pending.Days) == 0 {
		return nil
	}
	totals, err := c.totalsLocked()
	if err != nil {
		return err
	}
	oldest := now.AddDate(0, 0, -usageDaysKept).Format(time.DateOnly)
	for day := range totals.Days {
		if day < oldest {
			delete(totals.Days, day)
		}
	}
	data, err := json.Marshal(totals)
	if err != nil {
		return err
	}
	if err := writeStore(usageFile(), data); err != nil {
		return err
	}
	c.pending.Days = nil
	return nil
}

func startUsageCounts() {
	save := func() {
		if err := siteUsage.save(time.Now()); err != nil {
			log.Printf("Usage counts not saved, trying again later: %v", err)
		}
	}
	stop := make(chan os.Signal, 1)
	signal.Notify(stop, syscall.SIGTERM, os.Interrupt)
	go func() {
		for {
			select {
			case <-time.After(usageSaveEvery):
				save()
			case <-stop:
				save()
				os.Exit(0)
			}
		}
	}()
}

var saysItIsABot = regexp.MustCompile(`(?i)bot|crawl|spider|slurp|headless|preview|monitor`)

func countUse(r *http.Request, user User, what, from string) {
	if user.Role != "admin" && !saysItIsABot.MatchString(r.UserAgent()) {
		siteUsage.count(time.Now(), what, from)
	}
}

// Only their search pages: mail and shared documents are "other".
var searchEngines = regexp.MustCompile(`^(?:www\.|m\.|html\.|lite\.|(?:[a-z]{2}\.)?search\.)?(google|bing|duckduckgo|yahoo|ecosia|kagi|startpage|qwant|brave)\.(?:com?\.)?[a-z]{2,3}$`)

// cameFrom names a search engine. Any other site is only "other", so nobody's
// page or address is kept.
func cameFrom(host, own string) string {
	host = strings.ToLower(strings.TrimSpace(host))
	if ownHost, _, _ := strings.Cut(strings.ToLower(own), ":"); host == ownHost {
		return ""
	}
	if host == "" {
		return "direct"
	}
	if engine := searchEngines.FindStringSubmatch(host); engine != nil {
		return engine[1]
	}
	return "other"
}

// handleCount takes what only the page can see. It always answers the same.
func handleCount(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}
	defer w.WriteHeader(http.StatusNoContent)
	var request struct {
		What string `json:"what"`
		From string `json:"from"`
	}
	if fromAnotherSite(r) || json.NewDecoder(http.MaxBytesReader(w, r.Body, 1024)).Decode(&request) != nil || !pageCounts[request.What] {
		return
	}
	if _, wait, _ := publicUsage.take(time.Now(), addressRules("count", clientAddress(r), 120, time.Hour)); wait > 0 {
		return
	}
	var user User
	if signedIn := authenticateRequest(r); signedIn != nil {
		user = *signedIn
	}
	from := ""
	if request.What == countVisits {
		from = cameFrom(request.From, r.Host)
	}
	countUse(r, user, request.What, from)
}

func handleAdminUsage(w http.ResponseWriter, r *http.Request) {
	totals, err := siteUsage.totals()
	if err != nil {
		storeError(w, "usage counts", err)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(map[string]interface{}{"today": time.Now().Format(time.DateOnly), "days": totals.Days, "claude": claudeStatus(), "ollama": ollamaStatus()})
}

// keepUsage carries the totals over a restore, since they can't be made again.
// For a day in both, the larger count is the later one.
func keepUsage(root, staging string) error {
	names := []string{filepath.Join(root, "usage.json")}
	if _, err := os.Lstat(filepath.Join(root, restoreMarker)); err == nil {
		// An interrupted restore may have moved it already.
		moved, err := filepath.Glob(filepath.Join(root, replacedPrefix+"*", "usage.json"))
		if err != nil {
			return err
		}
		names = append(names, moved...)
	}
	target := filepath.Join(staging, "usage.json")
	kept, changed := usageTotals{}, false
	for _, name := range append([]string{target}, names...) {
		data, err := os.ReadFile(name)
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}
		if err != nil {
			return err
		}
		var more usageTotals
		if decodeStore(data, "days", &more) != nil {
			log.Printf("%s is damaged and stays with the replaced data", filepath.Base(name))
			continue
		}
		if kept.Days == nil {
			kept.Days = make(map[string]usageDay)
		}
		for day, counts := range more.Days {
			kept.Days[day] = usageDay{Counts: larger(kept.Days[day].Counts, counts.Counts), From: larger(kept.Days[day].From, counts.From)}
		}
		changed = changed || name != target
	}
	if !changed {
		return nil
	}
	data, err := json.Marshal(kept)
	if err != nil {
		return err
	}
	return writeStore(target, data)
}

func larger(a, b map[string]int) map[string]int {
	most := maps.Clone(a)
	for name, n := range b {
		if most == nil {
			most = make(map[string]int)
		}
		most[name] = max(most[name], n)
	}
	return most
}
