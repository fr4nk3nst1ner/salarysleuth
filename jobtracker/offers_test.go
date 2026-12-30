package main

import (
	"fmt"
	"os/exec"
	"strings"
	"testing"
)

func TestOfferSums(t *testing.T) {
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node is not installed")
	}
	if output, err := exec.Command(node, "testdata/offers-ui.cjs").CombinedOutput(); err != nil {
		t.Fatalf("%v\n%s", err, output)
	}
}

func TestOffers(t *testing.T) {
	publicSiteFixture(t)
	member := signedIn("public", "192.0.2.1")
	call := func(method, body string) (int, map[string]interface{}) {
		return member.call(requireAuth(handleSavedJobs), method, "/api/saved", body)
	}
	position := func(id string) (int, map[string]interface{}) {
		return member.call(requireAuth(handleOfferPosition), "GET", "/api/saved/position?job_id="+id, "")
	}
	save := func(id, company, title, place, salary string) {
		t.Helper()
		if code, reply := call("POST", fmt.Sprintf(`{"job_id":%q,"company":%q,"title":%q,"location":%q,"salary":%q,"offer":{"base":1}}`, id, company, title, place, salary)); code != 200 {
			t.Fatal(code, reply)
		}
	}
	save("one", "Somewhere", "Software Engineer", "Austin, TX", "")
	if code, _ := position("one"); code != 404 {
		t.Error("saving a job brought an offer along", code)
	}
	for _, bad := range []string{`{"base":-1}`, `{"base":1e12}`, `{"base":1,"vesting":[50,40]}`, `{"base":1,"vesting":[-50,150]}`, `{"base":1,"bonus":5,"bonus_percent":5}`, `{"base":1,"vesting":[10,10,10,10,10,10,10,10,10,5,5]}`, `{"base":"x"}`} {
		if code, _ := call("PATCH", `{"job_id":"one","offer":`+bad+`}`); code != 400 {
			t.Errorf("%s gave %d", bad, code)
		}
	}
	if code, reply := call("PATCH", `{"job_id":"one","offer":{"base":170000,"equity":1000,"vesting":[33,33,33]}}`); code != 200 || reply["offer"] == nil {
		t.Fatal(code, reply)
	}
	if code, reply := call("PATCH", `{"job_id":"one","stage":"offer"}`); code != 200 || reply["offer"] == nil {
		t.Fatal("a stage change lost the offer", code, reply)
	}

	// Eight Makers and Two Pays in Texas; Two Pays tops out at $160,000 there.
	code, reply := position("one")
	if code != 200 || reply["state"] != "Texas" || reply["companies"] != 9.0 || reply["higher"] != 8.0 || len(reply["examples"].([]interface{})) != maxOfferExamples || reply["low"] != 150000.0 {
		t.Errorf("%d %v", code, reply)
	}
	if text := fmt.Sprint(reply); strings.Contains(text, "Linked") || strings.Contains(text, "1,000,000") {
		t.Error("used LinkedIn's data", text)
	}
	if code, reply := call("PATCH", `{"job_id":"one","offer":{"base":500000}}`); code != 200 {
		t.Fatal(code, reply)
	}
	if _, reply := position("one"); reply["higher"] != 0.0 || reply["examples"] != nil {
		t.Error(reply)
	}
	// Too few in Colorado, so the whole country; never the company itself.
	save("two", "ACME", "Software Engineer", "Denver, CO", "")
	save("three", "Somewhere", "Head Chef", "Austin, TX", "")
	save("four", "Somewhere", "Software Engineer", "London", "£90,000")
	save("five", "Somewhere", "Software Engineer Intern", "Austin, TX", "")
	for _, id := range []string{"two", "three", "four", "five"} {
		if code, reply := call("PATCH", `{"job_id":"`+id+`","offer":{"base":100000}}`); code != 200 {
			t.Fatal(code, reply)
		}
	}
	if _, reply := position("two"); reply["state"] != nil || reply["companies"].(float64) < 9 || strings.Contains(fmt.Sprint(reply["examples"]), "Acme") {
		t.Error(reply)
	}
	for _, id := range []string{"three", "four", "five"} {
		if _, reply := position(id); reply["reason"] == nil {
			t.Error(id, reply)
		}
	}
	if code, reply := call("PATCH", `{"job_id":"one","offer":{"base":0}}`); code != 200 || reply["offer"] != nil {
		t.Error("not removed", code, reply)
	}
	if code, _ := signedIn("invited", "192.0.2.2").call(requireAuth(handleOfferPosition), "GET", "/api/saved/position?job_id=two", ""); code != 404 {
		t.Error("read someone else's offer", code)
	}
}

func TestOfferComparesLikeWithLike(t *testing.T) {
	cfg := getDefaultConfig()
	var all []*openRole
	add := func(company, title, pay string) {
		job := TagJob(Job{Company: company, Title: title, Location: "Austin, TX", SalaryRange: pay, Source: "lever"}, cfg)
		job.readFacts()
		all = append(all, &openRole{TaggedJob: job, States: map[string]bool{"TX": true}})
	}
	for i := range 6 {
		add(fmt.Sprintf("Maker %d", i), "Software Engineer", "$150,000 - $200,000")
	}
	add("Interns", "Software Engineer Intern (Summer 2027)", "$45/hr - $60/hr")
	add("Hours", "Software Engineer", "$55 - $70 an hour")
	add("Palantir", "Software Engineer", "$150,000 - $200,000")
	position := func(job SavedJob) offerPosition {
		job.Offer = &JobOffer{Base: 100000}
		return positionOf(job, cfg, all)
	}
	got := position(SavedJob{Company: "Palantir Technologies", Title: "Software Engineer", Location: "Austin, TX"})
	if got.Companies != 6 || got.Higher != 6 || got.Low != 150000 || got.Base != 100000 {
		t.Errorf("%+v", got)
	}
	for place, compared := range map[string]bool{"Austin, TX": true, "Remote": true, "United States": true, "London": false, "Berlin": false, "Bengaluru": false, "Toronto, ON, CA": false, "": false} {
		if got := position(SavedJob{Title: "Software Engineer", Location: place}); (got.Reason == "") != compared {
			t.Errorf("%q: %+v", place, got)
		}
	}
	for name, job := range map[string]SavedJob{
		"marked abroad": {Title: "Software Engineer", Location: "Perth, WA", International: true}, "rupees": {Title: "Software Engineer", Location: "Remote", Salary: "₹30,00,000"},
		"intern": {Title: "Software Engineer Intern, Summer 2027", Location: "Austin, TX"},
	} {
		if got := position(job); got.Reason == "" {
			t.Errorf("%s: %+v", name, got)
		}
	}
}

func TestLevelsAreWholeWords(t *testing.T) {
	cfg, err := LoadConfig()
	if err != nil {
		t.Fatal(err)
	}
	for title, want := range map[string]string{
		"Software Engineer Intern (Summer 2027)": "junior", "Software Engineering Co-op, 2027": "junior", "Senior Internship Program": "junior",
		"Internal Tools Engineer": "mid", "International Payroll Engineer": "mid", "Software Engineer III": "mid", "Security Analyst 2": "mid",
		"Associate Security Engineer": "junior", "Entry-Level Analyst": "junior", "Jr. Tester": "junior", "Sr.Engineer": "senior", "Sr. Engineer": "senior", "Sr Engineer": "senior",
		"Team Leader": "management", "Tech Lead": "management", "Misleading Ads Analyst": "mid", "Staff Engineer": "senior", "VP, Security": "executive",
	} {
		if got := TagJob(Job{Title: title}, cfg).Tags.Level; got != want {
			t.Errorf("%s is %q, want %q", title, got, want)
		}
	}
}
