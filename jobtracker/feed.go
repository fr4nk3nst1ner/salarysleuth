package main

import (
	"bytes"
	"cmp"
	"encoding/xml"
	"log"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
)

// A feed's address holds the filters, so it needs no account and nothing is
// kept about who reads it. Like the other public pages it leaves LinkedIn out.

const (
	feedDays  = 30
	feedItems = 100
	maxFeeds  = 200 // Kept in memory.
)

type feedCache struct {
	mu    sync.Mutex
	state string // Of the lists the feeds were made from.
	feeds map[string][]byte
}

var feeds feedCache

// filterFrom reads a filter from an address, as link writes it.
func filterFrom(values url.Values) ListFilter {
	number := func(name string) int {
		n, err := strconv.Atoi(values.Get(name))
		if err != nil || n < 0 || n > 10_000_000 {
			return 0
		}
		return n
	}
	on := func(name string) bool { return values.Get(name) == "1" }
	return ListFilter{
		Text: values.Get("q"), Category: values.Get("category"), Level: values.Get("level"), Certification: values.Get("cert"),
		Source: values.Get("source"), Place: values.Get("place"), Hide: values.Get("hide"), Clearance: values.Get("clearance"),
		Visa: values.Get("visa"), Skills: values.Get("skills"), MinPay: number("pay"), MaxYears: number("years"), Days: number("posted"),
		Remote: on("remote"), HasPay: on("salary"), Excluded: on("excluded"), International: on("international"),
	}.shortened()
}

func handleFeed(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}
	if _, wait, _ := publicUsage.take(time.Now(), addressRules("feed", clientAddress(r), 60, time.Hour)); wait > 0 {
		w.Header().Set("Retry-After", strconv.Itoa(int(wait.Seconds())+1))
		http.Error(w, "Too many requests. Hourly is often enough: jobs change once a day.", http.StatusTooManyRequests)
		return
	}
	values := r.URL.Query()
	id := values.Get("list")
	list := slices.IndexFunc(readyLists, func(l readyList) bool { return l.ID == id })
	if id != "" && list < 0 {
		http.NotFound(w, r)
		return
	}
	filter := filterFrom(values)
	if list >= 0 {
		filter.Category, filter.Certification, filter.Excluded = "", "", true // As on the page.
	}
	key, state := id+"?"+filter.link(), listsState()
	feeds.mu.Lock()
	if feeds.state != state || len(feeds.feeds) >= maxFeeds {
		feeds.state, feeds.feeds = state, make(map[string][]byte)
	}
	body := feeds.feeds[key]
	feeds.mu.Unlock()
	if body == nil {
		var err error
		if body, err = makeFeed(list, filter, time.Now()); err != nil {
			log.Printf("Feed: %v", err)
			http.Error(w, "The feed is unavailable right now", http.StatusServiceUnavailable)
			return
		}
		feeds.mu.Lock()
		if feeds.state == state {
			feeds.feeds[key] = body
		}
		feeds.mu.Unlock()
	}
	w.Header().Set("Content-Type", "application/rss+xml; charset=utf-8")
	w.Header().Set("Cache-Control", "public, max-age=1800")
	w.Header().Set("X-Robots-Tag", "noindex")
	w.Write(body)
}

// listsState changes when a scan saves a list, and every day, since ages are in
// days.
func listsState() string {
	state := time.Now().Format(time.DateOnly)
	files := []string{filepath.Join(config.DataDir, "jobs.json")}
	for _, list := range readyLists {
		files = append(files, list.file())
	}
	for _, file := range files {
		if info, err := os.Stat(file); err == nil {
			state += info.ModTime().String()
		}
	}
	return state
}

type feedItem struct {
	Title string `xml:"title"`
	Link  string `xml:"link"`
	Text  string `xml:"description"`
	Date  string `xml:"pubDate"`
	ID    struct {
		Permanent bool   `xml:"isPermaLink,attr"`
		Value     string `xml:",chardata"`
	} `xml:"guid"`
}

func makeFeed(list int, filter ListFilter, now time.Time) ([]byte, error) {
	cfg, err := LoadConfig()
	if err != nil {
		return nil, err
	}
	var store JobStore
	name, link := filter.name(cfg), filter.link()
	if list < 0 {
		store, err = readJobStore()
	} else {
		ready := readyLists[list]
		store, _, err = ready.read()
		values, _ := url.ParseQuery(link)
		values.Del("excluded")
		if name = ready.Name; len(values) > 0 {
			name += ": " + filterFrom(values).name(cfg)
		}
		values.Set("list", ready.ID)
		link = values.Encode()
	}
	if err != nil {
		return nil, err
	}
	boards := slices.DeleteFunc(TagJobs(store.Jobs, cfg), func(job TaggedJob) bool {
		return !slices.Contains(boardSources, job.Job.Source) || !strings.HasPrefix(job.Job.URL, "https://")
	})
	roles := newRoles(boards, filter, now.AddDate(0, 0, -feedDays))
	first := func(r role) time.Time {
		return slices.MinFunc(r.jobs, func(a, b Job) int { return a.FirstSeen.Compare(b.FirstSeen) }).FirstSeen
	}
	slices.SortStableFunc(roles, func(a, b role) int {
		return cmp.Or(first(b).Compare(first(a)), cmp.Compare(a.jobs[0].Title, b.jobs[0].Title))
	})
	var items []feedItem
	for _, role := range roles[:min(len(roles), feedItems)] {
		job := role.jobs[0]
		text := []string{job.Company, job.Location}
		if len(role.jobs) > 1 {
			text[1] += " and " + counted(len(role.jobs)-1, "other listing", "other listings")
		}
		if pay := plainPay(job.SalaryRange); pay != "" {
			text = append(text, pay)
		}
		item := feedItem{Title: job.Title + " at " + job.Company, Link: job.URL, Text: strings.Join(text, " · "), Date: first(role).UTC().Format(time.RFC1123Z)}
		item.ID.Value = job.ID
		items = append(items, item)
	}
	home := siteURL() + "/"
	if link != "" {
		home += "#" + link
	}
	type channel struct {
		Title   string     `xml:"title"`
		Link    string     `xml:"link"`
		Text    string     `xml:"description"`
		Updated string     `xml:"lastBuildDate"`
		Minutes int        `xml:"ttl"`
		Items   []feedItem `xml:"item"`
	}
	var body bytes.Buffer
	body.WriteString(xml.Header)
	err = xml.NewEncoder(&body).Encode(struct {
		XMLName xml.Name `xml:"rss"`
		Version string   `xml:"version,attr"`
		Channel channel  `xml:"channel"`
	}{Version: "2.0", Channel: channel{
		Title: "SalarySleuth: " + name, Link: home, Text: "New jobs from company job boards that match these filters.",
		Updated: store.LastUpdated.UTC().Format(time.RFC1123Z), Minutes: 360, Items: items,
	}})
	return body.Bytes(), err
}
