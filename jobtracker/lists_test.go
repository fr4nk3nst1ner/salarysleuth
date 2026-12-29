package main

import (
	"context"
	"encoding/json"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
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
		if list.fits(title) != want {
			t.Errorf("%q: want %t", title, want)
		}
	}
}

// boardsFind follows TitleMatches in the scraper, which is another module.
func boardsFind(title, search string) bool {
	title = strings.ToLower(title)
	for _, term := range strings.Split(strings.ToLower(search), "|") {
		phrase := strings.Trim(term, `"`)
		if strings.Contains(title, phrase) {
			return true
		}
		words, found := 0, 0
		for _, word := range strings.Fields(phrase) {
			if len(word) < 4 || phrase != term {
				continue
			}
			words++
			if stem := regexp.MustCompile(`(?:ing|ers|er|s)$`).ReplaceAllString(word, ""); len(stem) >= 4 {
				word = stem
			}
			if strings.Contains(title, word) {
				found++
			}
		}
		if words > 0 && found == words {
			return true
		}
	}
	return false
}

func TestMoreReadyListTitles(t *testing.T) {
	for id, titles := range map[string]map[string]bool{
		"software": {
			"Backend Engineer": true, "Back-End Developer": true, "Senior Frontend Developer": true, "Mobile Engineer, iOS": true, "Software Architect": true, "Web Architect": true, "Full Stack Programmer": true, "Senior Full-Stack Engineer": true,
			"Business Development Representative": false,
		},
		"devops": {
			"Senior DevOps Engineer I": true, "DevOps": true, "Site Reliability Engineer, Infrastructure Security": true, "Senior SRE - Lead": true, "Software Engineer, Cloud Infrastructure": true,
			"Staff Platform Engineer": true, "Engineering Manager, Infrastructure (Device Trust)": true, "Software Engineer, Site Reliability (SRE)": true,
			"Electrical Engineer, Launch Infrastructure": false, "Shipyard Production Engineer": false, "Site Reliability Operations Analyst - Legal": false, "Client Platform Engineer": false,
			"Software Engineer, Billing Platform": false, "Infrastructure Security Engineer": false, "Technical Recruiter, Production Engineering": false, "Technical Recruiter, SRE": false, "Dev Ops Lead": true, "Dev-Ops Manager": true, "Senior Cloud Infra Engineer": true,
		},
		"data": {
			"Data Scientist II, Fraud & Risk": true, "Senior Analytics Engineer": true, "Head of Data Science": true, "Senior Product Analyst": true, "BI Developer": true, "Software Engineer, Data Engineering (X)": true,
			"Product Engineer, AI": false, "Data Center Technician": false, "Sr. Product Manager, Data Engineering": false, "Mobility Analyst": false, "Rabbi Engineer": false, "Quantitative Scientist": true, "Senior BI Engineer": true,
		},
		"product": {
			"Principal Product Manager, Security": true, "Director, Product Management - Design Systems": true, "Director of Product, Growth": true, "Product Lead, Funnel": true, "VP, Product": true,
			"Head of Product Partnerships": false, "Recruiter, Product Management": false, "Vice President, Product": true, "Chief Product Officer": true, "Director, Product Design": false, "Senior Product Designer": false, "Product Marketing Manager": false, "Production Manager": false, "Director, Product PR": false,
		},
	} {
		for _, list := range readyLists {
			for title, want := range titles {
				if list.ID == id && list.fits(title) != want {
					t.Errorf("%s %q: want %t", id, title, want)
				}
				if list.ID == id && want && !boardsFind(title, list.Boards) {
					t.Errorf("%s: its own board search misses %q", id, title)
				}
			}
		}
	}
	for _, list := range readyLists {
		if list.Boards == "" || list.Query == "" || list.Pages == 0 || list.Days == 0 || !regexp.MustCompile(`^[a-z]+$`).MatchString(list.ID) {
			t.Errorf("%s: incomplete", list.ID)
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
	status, boardScans := "success", 0
	page := "https://www.linkedin.com/jobs/view/1234567890"
	scan := func(ctx context.Context, query string, pages int) []sourceOutcome {
		scope := scopeOf(ctx)
		if scope.international || !scope.refresh {
			t.Errorf("scan: %+v %q %d", scope, query, pages)
		}
		if scope.sources[0] == "linkedin" {
			if query == "Software Engineer" && (pages != 10 || scope.days != 7) {
				t.Errorf("scan: %+v %q %d", scope, query, pages)
			}
			return []sourceOutcome{{Source: "linkedin", Status: "success", Final: true, Jobs: []Job{{ID: "c", Title: "Backend Engineer", Company: "Other", Source: "linkedin", URL: page}}}}
		}
		boardScans++
		if !strings.Contains(query, "|Programmer|DevOps|") || !strings.HasSuffix(query, "Chief Product Officer") {
			t.Errorf("boards were asked for %q", query)
		}
		boards := []Job{{ID: "a", Title: "Software Engineer", Company: "Acme", Source: "lever", SalaryRange: "$100,000 - $150,000"}, {ID: "b", Title: "Product Manager", Company: "Acme", Source: "lever"}}
		if status != "success" {
			boards = nil
		}
		return []sourceOutcome{{Source: "lever", Status: status, Final: true, Jobs: boards}}
	}
	if err := refreshReadyLists(context.Background(), scan); err != nil {
		t.Fatal(err)
	}
	code, jobs := openList(t, "software")
	if code != 200 || len(jobs) != 2 {
		t.Fatalf("%d %+v", code, jobs)
	}
	if _, products := openList(t, "product"); boardScans != 1 || len(products) != 1 || products[0].Job.ID != "b" {
		t.Errorf("one read of the boards fills every list: %d reads, %+v", boardScans, products)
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
	if problems := readyListProblems(time.Now().Add(48 * time.Hour)); len(problems) != len(readyLists) || !strings.Contains(problems[0], "last updated") {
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
