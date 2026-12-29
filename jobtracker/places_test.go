package main

import (
	"os/exec"
	"strings"
	"testing"
)

func TestStatesInLocations(t *testing.T) {
	for location, want := range map[string]string{
		"New York City, NY; San Francisco, CA | Seattle, WA; Washington, DC": "CA DC NY WA",
		"Livingston, NJ / New York, NY / Sunnyvale, CA / Bellevue, WA":       "CA NJ NY WA",
		"Washington, District of Columbia, United States":                    "DC",
		"Washington, D.C.":                      "DC",
		"San Mateo, CA United States":           "CA",
		"Costa Mesa, California, United States": "CA",
		"New York, New York, USA":               "NY",
		"Texas, United States":                  "TX",
		"US-WA-Bellevue; US-CA-Menlo Park":      "CA WA",
		"US - San Francisco":                    "CA",
		"US - California":                       "CA",
		"Massachusetts - Boston":                "MA",
		"Kansas City, MO":                       "MO",
		"Charleston, West Virginia":             "WV",
		"Seattle Office; New York City Office":  "NY WA",
		"Greater Sacramento":                    "CA",
		"Salt Lake City Metropolitan Area":      "UT",
		"Atlanta (Remote Friendly)":             "GA",
		"Remote - US; San Francisco; New York":  "CA NY",
		"San Francisco, New York, Seattle":      "CA NY WA",
		"Austin, TX, Denver, CO":                "CO TX",
		"New York, NY or Austin, TX":            "NY TX",
		"Portland, Oregon Metropolitan Area":    "OR",
		"Dallas-Fort Worth Metroplex":           "TX",
		"Washington DC-Baltimore Area":          "DC",
		"Remote (Texas)":                        "TX",
		"Remote (San Francisco, CA)":            "CA",
		"IN - Bangalore":                        "",
		"Remote, US":                            "",
		"United States":                         "",
		"":                                      "",
	} {
		if got := strings.Join(statesIn(Job{Location: location}), " "); got != want {
			t.Errorf("%q: got %q, want %q", location, got, want)
		}
	}
	if got := statesIn(Job{Location: "Tbilisi, Georgia", International: true}); got != nil {
		t.Errorf("a job abroad is in %v", got)
	}
}

func TestYearlyPay(t *testing.T) {
	for text, want := range map[string][2]float64{
		"$158,400 - $320,000":               {158400, 320000},
		"$150K - $200K":                     {150000, 200000},
		"$150 - $200K":                      {150000, 200000},
		"$50 - $75.50/hr":                   {104000, 157040},
		"$60 - $80/per-hour-wage":           {124800, 166400},
		"$8,000 - $10,000/per-month-salary": {96000, 120000},
		"$2,000/week":                       {104000, 104000},
		"EUR 150,000 - 170,000":             {150000, 170000},
		"150,000 people":                    {0, 0},
		"$40 per hour":                      {83200, 83200},
		"CA$120,000 - CA$150,000":           {120000, 150000},
		"$90,000 - $95,000/per-year-salary": {90000, 95000},
		"Not Available":                     {0, 0},
		"":                                  {0, 0},
	} {
		if low, high := yearlyPay(text); low != want[0] || high != want[1] {
			t.Errorf("%q: got %v-%v, want %v", text, low, high, want)
		}
	}
}

func TestPayReadLaterUpdatesFilters(t *testing.T) {
	registry := &searchRegistry{runs: map[string]*searchRun{"run": {results: []TaggedJob{{Job: Job{URL: "https://example.com/1", Source: "linkedin"}}}}}}
	registry.setPay("run", "https://example.com/1", posting{Pay: "$150K - $200K"})
	if tags := registry.runs["run"].results[0].Tags; tags.PayLow != 150000 || tags.PayHigh != 200000 {
		t.Errorf("filters see %v-%v", tags.PayLow, tags.PayHigh)
	}
}

func TestListPage(t *testing.T) {
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node not installed")
	}
	for _, script := range []string{"list-ui", "pay-ui"} {
		if output, err := exec.Command(node, "testdata/"+script+".cjs").CombinedOutput(); err != nil {
			t.Errorf("%s: %v\n%s", script, err, output)
		}
	}
}
