package main

import (
	"context"
	"encoding/json"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func openList(t *testing.T, id string) (int, []TaggedJob) {
	t.Helper()
	response := httptest.NewRecorder()
	handleReadyList(response, httptest.NewRequest("GET", "/api/lists/"+id, nil))
	var body struct{ Jobs []TaggedJob }
	json.Unmarshal(response.Body.Bytes(), &body)
	return response.Code, body.Jobs
}

func TestReadyListTitles(t *testing.T) {
	list := readyLists[0]
	for title, want := range map[string]bool{
		"Senior Software Engineer, Backend": true, "Full-Stack Developer": true, "Developer, Front End": true, "Software Engineering Intern": true,
		"Backend Engineer": true, "Software Architect": true,
		"Product Manager, Deploy Data": false, "Software Account Executive": false, "Senior Interior Designer": false, "Security Engineer": false,
	} {
		if list.Title.MatchString(title) != want {
			t.Errorf("%q: want %t", title, want)
		}
	}
}

func TestReadyListIsKeptAndServed(t *testing.T) {
	storageFixture(t)
	oldUsage := publicUsage
	publicUsage = newUsageLimiter()
	t.Cleanup(func() { publicUsage = oldUsage })
	saveJobs(t, Job{ID: "main", Title: "Security Engineer", Company: "Acme", Source: "lever", LastSeen: time.Now()})
	mainList, _ := os.ReadFile(filepath.Join(config.DataDir, "jobs.json"))
	if code, _ := openList(t, "software"); code != 404 {
		t.Fatalf("a list that was never made: %d", code)
	}
	status := "success"
	page := "https://www.linkedin.com/jobs/view/1234567890"
	scan := func(ctx context.Context, query string, pages int) []sourceOutcome {
		if scope := scopeOf(ctx); scope.international || !scope.refresh || query != "Software Engineer" || pages != 10 {
			t.Errorf("scan: %+v %q %d", scope, query, pages)
		}
		boards := []Job{{ID: "a", Title: "Software Engineer", Company: "Acme", Source: "lever", SalaryRange: "$100,000 - $150,000"}, {ID: "b", Title: "Product Manager", Company: "Acme", Source: "lever"}}
		if status != "success" {
			boards = nil
		}
		return []sourceOutcome{{Source: "lever", Status: status, Final: true, Jobs: boards},
			{Source: "linkedin", Status: "success", Final: true, Jobs: []Job{{ID: "c", Title: "Backend Engineer", Company: "Other", Source: "linkedin", URL: page}}}}
	}
	if err := refreshReadyLists(context.Background(), scan); err != nil {
		t.Fatal(err)
	}
	code, jobs := openList(t, "software")
	if code != 200 || len(jobs) != 2 {
		t.Fatalf("%d %+v", code, jobs)
	}
	first := jobs[0].Job.FirstSeen
	status = "failed"
	if refreshReadyLists(context.Background(), scan) == nil {
		t.Error("a failed source was not reported")
	}
	if _, jobs = openList(t, "software"); len(jobs) != 2 || !jobs[0].Job.FirstSeen.Equal(first) {
		t.Fatalf("a failed source lost jobs or their dates: %+v", jobs)
	}
	if now, _ := os.ReadFile(filepath.Join(config.DataDir, "jobs.json")); string(now) != string(mainList) {
		t.Error("the main list changed")
	}

	// Pay read from a job's page reaches this list too.
	if _, err := savePostedPay(context.Background(), map[string]posting{page: {Pay: "$120,000 - $160,000", Details: &JobDetails{Years: 4}}}); err != nil {
		t.Fatal(err)
	}
	_, jobs = openList(t, "software")
	for _, job := range jobs {
		if job.Job.Source == "linkedin" && (job.Job.Details == nil || job.Job.Details.Years != 4) {
			t.Errorf("no details: %+v", job)
		}
		if job.Tags.PayLow == 0 {
			t.Errorf("no pay: %+v", job)
		}
	}

	if problems := readyListProblems(time.Now()); len(problems) != 0 {
		t.Error(problems)
	}
	if problems := readyListProblems(time.Now().Add(48 * time.Hour)); len(problems) != 1 || !strings.Contains(problems[0], "last updated") {
		t.Error(problems)
	}
	if err := os.WriteFile(readyLists[0].file(), []byte("{"), 0600); err != nil {
		t.Fatal(err)
	}
	if code, _ := openList(t, "software"); code != 503 {
		t.Errorf("damaged list: %d", code)
	}
	if refreshReadyLists(context.Background(), scan) == nil {
		t.Error("a damaged list was replaced")
	}
	if len(readyListProblems(time.Now())) != 1 {
		t.Error("a damaged list was not reported")
	}
	if code, _ := openList(t, "../users"); code != 404 {
		t.Errorf("unknown list: %d", code)
	}
}
