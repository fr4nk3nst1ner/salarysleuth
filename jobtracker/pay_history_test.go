package main

import (
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"
)

func payJobs() []Job {
	var jobs []Job
	for i := range 12 {
		jobs = append(jobs, Job{ID: fmt.Sprint(i), Title: fmt.Sprintf("Senior Security Engineer %d", i), Company: fmt.Sprintf("Company %d", i%4), Location: "Austin, TX",
			Source: "lever", SalaryRange: fmt.Sprintf("$%d,000 - $%d,500", 100+i*7, 150+i*9), FirstSeen: time.Now(), LastSeen: time.Now()})
	}
	repeat := jobs[0]
	repeat.ID, repeat.Location, repeat.SalaryRange = "again", "Reno, NV", "$90,000 - $95,000"
	return append(jobs, repeat,
		Job{ID: "ca", Title: "Security Lead", Company: "North", Location: "Austin, TX", Source: "lever", SalaryRange: "CA$900,000"},
		Job{ID: "gb", Title: "Security Lead", Company: "Abroad", Location: "London, UK", International: true, Source: "lever", SalaryRange: "$900,000"},
		Job{ID: "no", Title: "Security Lead", Company: "Quiet", Location: "Austin, TX", Source: "lever"})
}

func TestPayAgreesWithThePage(t *testing.T) {
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node not installed")
	}
	jobs := TagJobs(payJobs(), getDefaultConfig())
	rows := payRows(jobs, func(job TaggedJob) []string { return append([]string{"all"}, job.Tags.States...) })
	input, _ := json.Marshal(map[string]interface{}{"jobs": jobs, "rows": rows})
	command := exec.Command(node, "testdata/pay-agree.cjs")
	command.Stdin = strings.NewReader(string(input))
	if output, err := command.CombinedOutput(); err != nil {
		t.Fatalf("%v\n%s", err, output)
	}
}

func TestPayHistoryKeepsOneSummaryADay(t *testing.T) {
	storageFixture(t)
	now := time.Now()
	save := func(at time.Time, jobs []Job) {
		t.Helper()
		if err := saveJobStore(JobStore{LastUpdated: at, Jobs: jobs}); err != nil {
			t.Fatal(err)
		}
	}
	read := func() payHistory {
		var history payHistory
		if _, err := readStore(payHistoryFile(), "days", &history); err != nil {
			t.Fatal(err)
		}
		return history
	}
	record := func(at time.Time) {
		t.Helper()
		if err := recordPay(at); err != nil {
			t.Fatal(err)
		}
	}
	jobs := payJobs()
	save(now.AddDate(0, 0, -1), jobs)
	record(now)
	if len(read().Days) != 0 {
		t.Fatal("recorded a day without a scan")
	}
	record(now.AddDate(0, 0, -1))
	save(now, jobs[:6])
	record(now)
	save(now, jobs)
	record(now)
	days := read().Days
	if len(days) != 2 || days[1].Date != now.Format(time.DateOnly) || days[1].Pay["all"].Roles != 12 || days[1].Pay["state:TX"].Employers != 4 {
		t.Fatalf("%+v", days)
	}
	if err := readyLists[0].save(JobStore{LastUpdated: now, Jobs: jobs}); err != nil {
		t.Fatal(err)
	}
	record(now)
	if list := read().Days[1].Lists["software"]; list["all"].Roles != 12 || len(read().Days) != 2 {
		t.Fatalf("software list: %+v", list)
	}
	if _, thin := days[1].Pay["state:NV"]; thin {
		t.Error("one job was called typical")
	}
	if err := os.WriteFile(payHistoryFile(), []byte("{"), 0600); err != nil {
		t.Fatal(err)
	}
	if recordPay(now) == nil {
		t.Error("a damaged history was replaced")
	}
	if data, _ := os.ReadFile(payHistoryFile()); string(data) != "{" {
		t.Error("a damaged history was changed")
	}
}
