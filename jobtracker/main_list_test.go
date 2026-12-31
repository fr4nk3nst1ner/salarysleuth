package main

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

func manyJobs() []Job {
	var jobs []Job
	start := time.Now().Add(-240 * time.Hour)
	for i := range 230 {
		jobs = append(jobs, Job{ID: fmt.Sprint("job", i), Title: fmt.Sprint("Security Role ", i/2), Company: "Acme, Inc.", Location: "Austin, TX", Source: "lever",
			SalaryRange: fmt.Sprintf("$%d,000 - $%d,000", 100+i%7, 150+i%40), FirstSeen: start.Add(time.Duration(i%5) * time.Hour), LastSeen: time.Now()})
	}
	for i := range 230 {
		switch {
		case i%19 == 0:
			jobs[i].International = true
		case i%17 == 0:
			jobs[i].SalaryRange = ""
		case i%23 == 0:
			jobs[i].Title = "security role " + fmt.Sprint(i/2) + "!" // Shares a card.
		}
	}
	return append(jobs, Job{ID: "sales", Title: "Security Sales Manager", Company: "Acme", Source: "ashby", SalaryRange: "$900,000", FirstSeen: start, LastSeen: time.Now()})
}

func TestFirstRolesAgreeWithThePage(t *testing.T) {
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node not installed")
	}
	cfg := getDefaultConfig()
	list := newPageList(JobStore{Jobs: manyJobs()}, cfg)
	input, _ := json.Marshal(map[string]json.RawMessage{"jobs": list.jobs, "first": list.first})
	command := exec.Command(node, "testdata/first-agree.cjs")
	command.Stdin = strings.NewReader(string(input))
	if output, err := command.CombinedOutput(); err != nil {
		t.Fatalf("%v\n%s", err, output)
	}
}

func getMainList(t *testing.T, address string) (*httptest.ResponseRecorder, []TaggedJob) {
	t.Helper()
	w := httptest.NewRecorder()
	handleMainList(w, httptest.NewRequest("GET", address, nil))
	var jobs []TaggedJob
	if err := json.Unmarshal(w.Body.Bytes(), &jobs); err != nil || w.Code != http.StatusOK {
		t.Fatalf("%s: %d %v", address, w.Code, err)
	}
	return w, jobs
}

func TestMainListIsKeptUntilItChanges(t *testing.T) {
	phase1Data(t)
	old := appConfig
	appConfig = getDefaultConfig()
	t.Cleanup(func() { appConfig = old })
	many := append(manyJobs(), Job{ID: "tags", Title: "Red Team Penetration Tester, Cloud Application Security Researcher (OSCP, OSCE, CISSP, GPEN)", Company: "Acme"})
	if tags := TagJob(many[len(many)-1], appConfig).Tags; len(tags.Categories) < 3 || len(tags.Certifications) < 2 {
		t.Fatalf("%v: a job with more tags is needed here", tags)
	}
	for range 20 {
		if newPageList(JobStore{Jobs: slices.Clone(many)}, appConfig).version != newPageList(JobStore{Jobs: slices.Clone(many)}, appConfig).version {
			t.Fatal("the same jobs gave two lists")
		}
	}
	if err := saveJobStore(JobStore{Jobs: manyJobs()}); err != nil {
		t.Fatal(err)
	}
	request := httptest.NewRequest("GET", "/", nil)
	list := currentMainList(request, appConfig)
	if currentMainList(request, appConfig) != list {
		t.Error("made again with nothing changed")
	}
	page := httptest.NewRecorder()
	handleIndex(page, request)
	address := mainListAddress + "?v=" + list.version
	if body := page.Body.String(); strings.Count(body, address) != 2 || strings.Contains(body, `"id":"job1"`) || strings.Contains(body, "{{FIRST") {
		t.Error("the page needs the list's address twice, and only the first roles")
	}
	w, jobs := getMainList(t, address)
	if len(jobs) != 231 || !strings.Contains(w.Header().Get("Cache-Control"), "immutable") || !strings.Contains(w.Header().Get("Cache-Control"), "private") {
		t.Errorf("%d jobs, %q", len(jobs), w.Header().Get("Cache-Control"))
	}

	// A scan finishes after the page was made.
	if err := saveJobStore(JobStore{Jobs: manyJobs()[:50]}); err != nil {
		t.Fatal(err)
	}
	w, jobs = getMainList(t, address)
	if len(jobs) != 50 || w.Header().Get("Cache-Control") != "no-store" {
		t.Errorf("after a scan: %d jobs, %q", len(jobs), w.Header().Get("Cache-Control"))
	}
	if changed := currentMainList(request, appConfig); changed.version == list.version {
		t.Error("another list under the same name")
	}

	// Facts that change without a scan.
	mainListCache.list.made = time.Now().Add(-mainListMaxAge)
	before := mainListCache.list
	again := currentMainList(request, appConfig)
	if again == before {
		t.Error("an old list was kept")
	}
	if again.version != before.version {
		t.Error("the same jobs got another address, so browsers would fetch them again")
	}

	// A damaged file shows no jobs, and recovers.
	name := filepath.Join(config.DataDir, "jobs.json")
	good, _ := os.ReadFile(name)
	if err := os.WriteFile(name, []byte("{"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, jobs = getMainList(t, mainListAddress); len(jobs) != 0 {
		t.Error("jobs from a damaged file")
	}
	if err := os.WriteFile(name, good, 0600); err != nil {
		t.Fatal(err)
	}
	if _, jobs = getMainList(t, mainListAddress); len(jobs) != 50 {
		t.Errorf("after repair: %d jobs", len(jobs))
	}
	w = httptest.NewRecorder()
	handleMainList(w, httptest.NewRequest("POST", mainListAddress, nil))
	if w.Code != http.StatusMethodNotAllowed {
		t.Errorf("POST: %d", w.Code)
	}
}
