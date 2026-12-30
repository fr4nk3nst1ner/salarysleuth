package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestPruneDescriptions(t *testing.T) {
	config.DataDir = t.TempDir()
	old := time.Now().Add(-keepDescriptions - time.Hour)
	file := func(name string, at time.Time) string {
		path := filepath.Join(config.DataDir, descriptionsName, name[:2], name)
		os.MkdirAll(filepath.Dir(path), 0700)
		os.WriteFile(path, []byte("x"), 0600)
		os.Chtimes(path, at, at)
		return path
	}
	inMain, inList := file("aa1.gz", old), file("bb1.gz", old)
	recent, unused, part := file("cc1.gz", time.Now()), file("dd1.gz", old), file(".part-1", old)
	if err := saveJobStore(JobStore{Jobs: []Job{{ID: "1", Details: &JobDetails{Text: "aa1"}}, {ID: "2"}}}); err != nil {
		t.Fatal(err)
	}
	if err := readyLists[0].save(JobStore{Jobs: []Job{{ID: "3", Details: &JobDetails{Text: "bb1"}}}}); err != nil {
		t.Fatal(err)
	}
	// A list that can't be read may use any of them.
	broken := readyLists[1].file()
	os.WriteFile(broken, []byte("{"), 0600)
	pruneDescriptions(time.Now())
	if _, err := os.Stat(unused); err != nil {
		t.Fatal("deleted while a list could not be read")
	}
	os.Remove(broken)
	pruneDescriptions(time.Now())
	for path, kept := range map[string]bool{inMain: true, inList: true, recent: true, unused: false, part: false} {
		if _, err := os.Stat(path); (err == nil) != kept {
			t.Errorf("%s: kept should be %v", path, kept)
		}
	}
}

func TestLongSkillFilters(t *testing.T) {
	names := []string{"Vulnerability management", "Infrastructure as code", "Penetration testing", "Distributed systems", "Incident response"}
	job := TaggedJob{Job: Job{Details: &JobDetails{Skills: names}}}
	all := strings.Join(names, ",")
	if f := (ListFilter{Skills: all}).shortened(); !f.matches(job) || f.Skills != all {
		t.Errorf("cut to %q", f.Skills)
	}
	if got := (SearchFilters{Skills: all}).shortened().Skills; got != all {
		t.Errorf("history cut to %q", got)
	}
	if got := shortenSkills(strings.Repeat("Go, ", 50)); got != "Go,Go,Go,Go,Go,Go,Go,Go" {
		t.Errorf("%q", got)
	}
}

func TestDescriptionsStayOnTheServer(t *testing.T) {
	jobs := []Job{{ID: "1", Title: "Engineer", Details: &JobDetails{Years: 3, Skills: []string{"Go"}, Text: "abc123"}}}
	page, _ := json.Marshal(TagJobs(jobs, getDefaultConfig()))
	if strings.Contains(string(page), "abc123") || !strings.Contains(string(page), `"skills":["Go"]`) {
		t.Errorf("sent %s", page)
	}
	if jobs[0].Details.Text != "abc123" {
		t.Error("the saved job lost its description")
	}
	// Pay read during a search takes another way to the page.
	registry := newSearchRegistry()
	registry.runs["run"] = &searchRun{results: []TaggedJob{{Job: Job{URL: "u", Source: "linkedin"}}}}
	read := posting{Details: jobs[0].Details}
	registry.setPay("run", "u", read)
	if got := registry.runs["run"].results[0].Job.Details; got == nil || got.Text != "" || read.Details.Text == "" {
		t.Errorf("search sends %+v", got)
	}
	if !skipInBackup(descriptionsName) {
		t.Error("backups would hold every description")
	}
}
