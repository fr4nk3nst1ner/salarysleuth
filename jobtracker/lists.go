package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"
)

// readyList is a job type the daily scan keeps ready besides the security
// list, so it opens at once instead of needing a live search.
type readyList struct {
	ID, Name string
	Query    string // For LinkedIn, and a live search if the list isn't there.
	// For the company boards, which match titles loosely: words under four
	// letters count only in quotes. It must find all that Title and Maybe keep.
	Boards string
	Title  *regexp.Regexp
	// Titles that fit only when Not doesn't, as "platform engineer" does.
	Maybe, Not *regexp.Regexp
	Pages      int // Of LinkedIn results.
	Days       int // LinkedIn jobs posted in the last days; older ones stay a while.
}

var recruiterTitle = regexp.MustCompile(`(?i)\b(?:recruit\w*|sourcers?)\b`)

func (l readyList) fits(title string) bool {
	if recruiterTitle.MatchString(title) {
		return false // They name the jobs they hire for.
	}
	return l.Title.MatchString(title) || (l.Maybe != nil && l.Maybe.MatchString(title) && !l.Not.MatchString(title))
}

var readyLists = []readyList{{
	ID: "software", Name: "Software engineering", Query: "Software Engineer", Boards: `Software Engineer|Software Developer|Software Architect|Software Programmer|Backend|"back end"|"back-end"|Frontend|"front end"|"front-end"|Fullstack|"full stack"|"full-stack"|Mobile Engineer|Mobile Developer|Mobile Architect|"web developer"|"web engineer"|"web architect"|"web application"|"web platform"|"web development"|Programmer`,
	Title: regexp.MustCompile(`(?i)\b(?:software|full[- ]?stack|front[- ]?end|back[- ]?end|web|mobile)\b.*\b(?:engineer|developer|development|architect|programmer)|\b(?:engineer|developer|architect|programmer).*\b(?:software|full[- ]?stack|front[- ]?end|back[- ]?end|web|mobile)\b`),
	Pages: 10, Days: 7,
}, {
	ID: "devops", Name: "DevOps and SRE", Query: "DevOps Engineer",
	Boards: `DevOps|DevSecOps|"dev ops"|"dev-ops"|Site Reliability|"SRE"|Platform Engineer|Infrastructure|"infra"|Production Engineer|Cloud Engineer|Cloud Architect|Reliability Engineer|Kubernetes|Observability Engineer|Release Engineer|Build Engineer`,
	Title:  regexp.MustCompile(`(?i)\bdev(?:sec)?[ -]?ops (?:engineer|architect|lead|manager|developer)|\bdev(?:sec)?ops$|\bsite reliability engineer|\bSRE\b`),
	Maybe:  regexp.MustCompile(`(?i)\bdev(?:sec)?[ -]?ops\b|\b(?:platform|infrastructure|infra|cloud|cloud operations|reliability|kubernetes|observability|release|build|production) engineer(?:s|ing)?\b|\bcloud architect|\bengineer(?:ing)?\b.*[,(–-] ?(?:(?:core|cloud|production|compute|developer|platform|kubernetes|network|ai|ml|gpu) )?(?:infrastructure|kubernetes|site reliability|cloud foundations)(?: \(|$| and | &|,| -)`),
	Not:    regexp.MustCompile(`(?i)\b(?:security|data|electrical|electronics|mechanical|structural|civil|manufacturing|factory|shipyard|industrial|product|launch|hardware|test|sales|solutions?|support|analyst|intelligence|mission|simulat\w+|ground|sustainment|quality|account|marketing|financial|billing|payments?|avionics|starship|falcon|propulsion|facilities|construction|critical|client|center|vehicle|program|project|customer|design|documentation|certification|radar)\b`),
	Pages:  5, Days: 7,
}, {
	ID: "data", Name: "Data", Query: "Data Scientist",
	Boards: `Data Scientist|Data Science|Data Engineer|Data Analyst|Data Analytics|Data Architect|Analytics Engineer|Business Intelligence|"BI Analyst"|"BI Engineer"|"BI Developer"|Product Analyst|Product Scientist|Decision Scientist|Decision Analyst|Quantitative Analyst|Quantitative Scientist|Applied Scientist`,
	Title:  regexp.MustCompile(`\bBI (?:Analyst|Engineer|Developer)`),
	Maybe:  regexp.MustCompile(`(?i)\bdata (?:scien(?:ce|tists?)|engineer(?:s|ing)?|analysts?|analytics|architects?)\b|\banalytics engineer|\bbusiness intelligence (?:analyst|engineer|developer)|\b(?:product|decision|quantitative) (?:analyst|scientist)\b|\bapplied scientist\b`),
	Not:    regexp.MustCompile(`(?i)\b(?:account|sales engineer|solutions? (?:engineer|architect)|product manager|program manager|marketing manager|data center)\b`),
	Pages:  5, Days: 7,
}, {
	ID: "product", Name: "Product management", Query: "Product Manager",
	Boards: `Product Manager|Product Management|Product Owner|Product Lead|Product Director|Head Product|"VP Product"|"VP, Product"|"VP of Product"|Vice President Product|Chief Product Officer`,
	Title:  regexp.MustCompile(`(?i)\bproduct (?:managers?|management|owners?)\b|\bchief product officer\b`),
	Maybe:  regexp.MustCompile(`(?i)\bproduct (?:lead|director)\b|\b(?:head|director|vp|vice president)(?:,| of|, of)? (?:\w+ )?product(?:$|[,(]| -| –)`),
	Not:    regexp.MustCompile(`(?i)\b(?:design|designer|counsel|engineer|engineering|marketing|partnerships|sales|production|operations|PR)\b`),
	Pages:  5, Days: 7,
}}

func (l readyList) file() string { return filepath.Join(config.DataDir, "lists", l.ID+".json") }

func (l readyList) read() (store JobStore, found bool, err error) {
	found, err = readStore(l.file(), "jobs", &store)
	return store, found, err
}

func (l readyList) save(store JobStore) error {
	data, err := json.Marshal(store)
	if err != nil {
		return err
	}
	return writeStore(l.file(), data)
}

// refreshReadyLists returns the problems it met. They never stop the scan of
// the main list, which runs first.
func refreshReadyLists(ctx context.Context, scan func(context.Context, string, int) []sourceOutcome) error {
	// The company boards are read once for all lists.
	var searches []string
	for _, list := range readyLists {
		searches = append(searches, list.Boards)
	}
	boards := scan(withScope(ctx, scanScope{refresh: true, sources: boardSources}), strings.Join(searches, "|"), 1)
	var problems []error
	for _, list := range readyLists {
		linkedIn := scan(withScope(ctx, scanScope{refresh: true, sources: []string{"linkedin"}, days: list.Days}), list.Query, list.Pages)
		if err := list.refresh(slices.Concat(boards, linkedIn)); err != nil {
			problems = append(problems, fmt.Errorf("%s list: %w", list.Name, err))
		}
	}
	return errors.Join(problems...)
}

func (l readyList) refresh(outcomes []sourceOutcome) error {
	var observed []Job
	for i := range outcomes {
		observed = append(observed, outcomes[i].Jobs...)
		var kept []Job
		for _, job := range outcomes[i].Jobs {
			if l.fits(job.Title) {
				kept = append(kept, job)
			}
		}
		outcomes[i].Jobs = kept
	}
	err := withJobsLocked(func() error {
		before, _, err := l.read()
		if err != nil {
			return err // Never replace a list that can't be read.
		}
		_, after := mergeSourceResults(before, outcomes)
		recordJobEvents(l.ID, observed, outcomes, before.Jobs, after.Jobs, time.Now())
		log.Printf("%s list: %d jobs. %s", l.Name, len(after.Jobs), sourceSummary(after))
		return l.save(after)
	})
	if err != nil {
		return err
	}
	return outcomeError(outcomes)
}

// saveReadyListPay adds pay read from job pages. Call it with the jobs locked.
func saveReadyListPay(read map[string]posting) error {
	var problems []error
	for _, list := range readyLists {
		store, found, err := list.read()
		if err == nil && found {
			changed := false
			for _, job := range store.Jobs {
				_, known := read[job.URL]
				changed = changed || (known && needsReading(job))
			}
			if changed {
				setPostedPay(store.Jobs, read)
				err = list.save(store)
			}
		}
		problems = append(problems, err)
	}
	return errors.Join(problems...)
}

// readyListProblems is what the operator is told. A source that fails for the
// main list is already reported there.
func readyListProblems(now time.Time) []string {
	var problems []string
	for _, list := range readyLists {
		store, found, err := list.read()
		if err != nil {
			problems = append(problems, "The "+strings.ToLower(list.Name)+" list can't be read, so it can't be updated.")
		} else if late := scanLateAfter(); found && late > 0 && !store.LastUpdated.IsZero() && now.Sub(store.LastUpdated) > late {
			problems = append(problems, "The "+strings.ToLower(list.Name)+" list was last updated "+store.LastUpdated.Format("Mon, Jan 2 at 3:04 PM")+".")
		}
	}
	return problems
}

type readyListReply struct {
	source pageListSource
	made   time.Time
	body   []byte // Nil when the list is empty.
}

var readyListReplies = struct {
	sync.Mutex
	lists map[string]readyListReply
}{lists: make(map[string]readyListReply)}

// reply is the list as the page gets it. It is made once for everyone, because a
// long list takes much memory to make, and again only when it can have changed.
func (l readyList) reply(r *http.Request, cfg *AppConfig) ([]byte, error) {
	readyListReplies.Lock() // Visitors who come at once wait for one reply.
	defer readyListReplies.Unlock()
	source := pageListSource{file: l.file(), config: cfg, site: publicPages.Load()}
	info, err := os.Stat(source.file) // Before reading, so a change meanwhile is noticed.
	if os.IsNotExist(err) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	source.modified, source.size = info.ModTime(), info.Size()
	if kept, ok := readyListReplies.lists[l.ID]; ok && kept.source == source && time.Since(kept.made) < mainListMaxAge {
		return kept.body, nil
	}
	stored := storageSpan(r.Context(), "read ready list")
	store, _, err := l.read()
	stored()
	if err != nil {
		return nil, err
	}
	made := readyListReply{source: source, made: time.Now()}
	if len(store.Jobs) > 0 {
		made.body, err = json.Marshal(map[string]interface{}{
			"name": l.Name, "query": l.Query, "last_updated": store.LastUpdated, "jobs": addPageFacts(rankPay(dropRepeats(TagJobs(store.Jobs, cfg)), false)),
		})
		if err != nil {
			return nil, err
		}
	}
	readyListReplies.lists[l.ID] = made
	return made.body, nil
}

// handleReadyList is open to everyone, like the main page.
func handleReadyList(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}
	if _, wait, _ := publicUsage.take(time.Now(), addressRules("list", clientAddress(r), 30, time.Minute)); wait > 0 {
		w.Header().Set("Retry-After", "60")
		jsonError(w, "Too many requests. Try again in a minute.", http.StatusTooManyRequests)
		return
	}
	for _, list := range readyLists {
		if r.URL.Path != "/api/lists/"+list.ID {
			continue
		}
		cfg, err := LoadConfig()
		if err != nil {
			cfg = getDefaultConfig()
		}
		reply, err := list.reply(r, cfg)
		if err != nil {
			log.Printf("%s list: %v", list.Name, err)
			jsonError(w, "This list is unavailable right now", http.StatusServiceUnavailable)
			return
		}
		if reply == nil {
			break
		}
		w.Header().Set("Content-Type", "application/json")
		writeShared(w, reply)
		return
	}
	jsonError(w, "No such list", http.StatusNotFound)
}
