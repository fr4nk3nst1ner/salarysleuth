package main

import (
	"fmt"
	"testing"
)

func TestRankPay(t *testing.T) {
	job := func(company, title string, pay float64, categories ...string) TaggedJob {
		return TaggedJob{Job: Job{Company: company, Title: title}, Tags: JobTags{Level: "senior", PayLow: pay * 0.9, PayHigh: pay * 1.1, Categories: categories}}
	}
	// Ten employers with two jobs each, paying 100 to 190 thousand, and one with
	// a hundred jobs at 500, which must not set the scale.
	base := func() (jobs []TaggedJob) {
		for i := range 10 {
			for n := range 2 {
				jobs = append(jobs, job(fmt.Sprint("Company ", i), fmt.Sprint("Engineer ", n), 100000+float64(i)*10000, "appsec"))
			}
		}
		for n := range 100 {
			jobs = append(jobs, job("Giant", fmt.Sprint("Engineer ", n), 500000))
		}
		return jobs
	}
	rank := func(j TaggedJob, specialties bool) JobTags {
		jobs := rankPay(append(base(), j), specialties)
		return jobs[len(jobs)-1].Tags
	}
	if got := rank(job("New", "Engineer", 145000), false); got.PayRank != 45 || got.PayEmployers != 11 || got.PayGroup != "" {
		t.Errorf("5 of 11 employers pay less: %+v", got)
	}
	if got := rank(job("New", "Engineer", 145000, "appsec", "rare"), true); got.PayRank != 50 || got.PayEmployers != 10 || got.PayGroup != "appsec" {
		t.Errorf("the specialty is closer: %+v", got)
	}
	if got := rank(job("Giant", "Other", 400000), false); got.PayRank != 99 || got.PayEmployers != 10 {
		t.Errorf("an employer isn't compared with itself: %+v", got)
	}
	if got := rank(job("New", "Engineer", 90000), false); got.PayRank != 1 {
		t.Errorf("lowest: %+v", got)
	}
	wide, abroad, euros, junior, unpaid := job("N", "E", 145000), job("N", "E", 145000), job("N", "E", 145000), job("N", "E", 145000), job("N", "E", 0)
	wide.Tags.PayHigh = wide.Tags.PayLow * 2.1
	abroad.Job.International = true
	euros.Job.SalaryRange = "€130,000 - €160,000"
	junior.Tags.Level = "junior"
	for name, j := range map[string]TaggedJob{"wide": wide, "abroad": abroad, "euros": euros, "too few": junior, "unpaid": unpaid} {
		if got := rank(j, false); got.PayRank != 0 {
			t.Errorf("%s: %+v", name, got)
		}
	}
	for i, j := range rankPay(base()[:14], false) {
		if j.Tags.PayRank != 0 {
			t.Errorf("job %d is ranked among 6 employers", i)
		}
	}
}

func TestProductManagersAreNotAllManagers(t *testing.T) {
	for title, want := range map[string]string{
		"Product Manager": "mid", "Senior Product Manager": "senior", "Manager, Product Management": "management", "Director of Product Management": "management", "Associate Product Manager": "junior", "Engineering Manager": "management",
	} {
		if got := TagJob(Job{Title: title}, getDefaultConfig()).Tags.Level; got != want {
			t.Errorf("%s: %s, want %s", title, got, want)
		}
	}
}
