package main

import (
	"testing"
	"time"
)

func TestPastOfJobs(t *testing.T) {
	start := time.Date(2027, 1, 10, 15, 0, 0, 0, time.UTC)
	at := func(day int, event, id, posted string) jobEvent {
		return jobEvent{Time: start.AddDate(0, 0, day), List: "software", Event: event, ID: id, Company: "Acme, Inc.", Title: "Go Engineer", Location: "Austin, TX", Source: "lever", Posted: posted}
	}
	pay := func(day int, before, after string) jobEvent {
		event := at(day, jobPayChanged, "a", "2027-01-01")
		event.PayBefore, event.Pay = before, after
		return event
	}
	moved := func(event jobEvent) jobEvent { event.Source = "ashby"; return event }
	for name, test := range map[string]struct {
		events []jobEvent
		id     string
		want   jobPast
	}{
		"posted again": {[]jobEvent{at(0, jobOpen, "a", "2027-01-01"), at(20, jobOpened, "b", "2027-01-29"), at(18, jobClosed, "a", "2027-01-01")}, "b", jobPast{Again: 1, Since: "2027-01-01"}},
		"twice, in two lists": {[]jobEvent{at(0, jobOpen, "a", "2027-01-01"), at(0, jobOpen, "a", "2027-01-01"), at(9, jobClosed, "a", "2027-01-01"), at(9, jobClosed, "a", "2027-01-01"),
			at(20, jobOpened, "b", "2027-01-29"), at(20, jobOpened, "b", "2027-01-29"), at(30, jobClosed, "b", "2027-01-29"), at(31, jobOpened, "c", "2027-02-09")}, "c", jobPast{Again: 2, Since: "2027-01-01"}},
		"posted before the other closed":           {[]jobEvent{at(0, jobOpen, "a", "2027-01-01"), at(9, jobClosed, "a", "2027-01-01"), at(12, jobOpened, "b", "2027-01-05")}, "b", jobPast{}},
		"another opening beside it":                {[]jobEvent{at(0, jobOpen, "a", "2027-01-01"), at(9, jobClosed, "a", "2027-01-01"), at(20, jobOpened, "b", "2027-01-29"), at(25, jobOpened, "c", "2027-02-03")}, "c", jobPast{}},
		"another job board":                        {[]jobEvent{at(0, jobOpen, "a", "2027-01-01"), at(9, jobClosed, "a", "2027-01-01"), moved(at(20, jobOpened, "b", "2027-01-29"))}, "b", jobPast{}},
		"raised, seen a day later in another list": {[]jobEvent{pay(5, "$100,000 - $120,000", "$110,000 - $130,000"), pay(6, "$100,000 - $120,000", "$110,000 - $130,000")}, "a", jobPast{Raised: 1, PayWas: "$100,000 - $120,000"}},
		"raised twice, one list missing a step":    {[]jobEvent{pay(5, "$100,000", "$110,000"), pay(6, "$110,000", "$120,000"), pay(6, "$100,000", "$120,000")}, "a", jobPast{Raised: 2, PayWas: "$110,000"}},
		"hourly to yearly":                         {[]jobEvent{pay(5, "$60 - $70 an hour", "$150,000 - $170,000")}, "a", jobPast{}},
		"hourly both times":                        {[]jobEvent{pay(5, "$60/hr", "$65/hr")}, "a", jobPast{Raised: 1, PayWas: "$60/hr"}},
		"another opening is still open":            {[]jobEvent{at(0, jobOpen, "a", "2027-01-01"), at(0, jobOpen, "x", "2027-01-01"), at(9, jobClosed, "a", "2027-01-01"), at(9, jobOpened, "b", "2027-01-19")}, "b", jobPast{}},
		"only a new address":                       {[]jobEvent{at(0, jobOpen, "a", "2027-01-01"), at(9, jobClosed, "a", "2027-01-01"), at(9, jobOpened, "b", "2027-01-01")}, "b", jobPast{}},
		"long after":                               {[]jobEvent{at(0, jobOpen, "a", "2027-01-01"), at(9, jobClosed, "a", "2027-01-01"), at(80, jobOpened, "b", "2027-03-30")}, "b", jobPast{}},
		"dropped from a list":                      {[]jobEvent{at(0, jobOpen, "a", "2027-01-01"), at(9, jobDropped, "a", "2027-01-01"), at(10, jobOpened, "b", "2027-01-19")}, "b", jobPast{}},
		"raised, in two lists":                     {[]jobEvent{pay(5, "$100,000 - $120,000", "$110,000 - $130,000"), pay(5, "$100,000 - $120,000", "$110,000 - $130,000")}, "a", jobPast{Raised: 1, PayWas: "$100,000 - $120,000"}},
		"lowered":                                  {[]jobEvent{pay(5, "$110,000 - $130,000", "$100,000 - $130,000")}, "a", jobPast{Lowered: 1, PayWas: "$110,000 - $130,000"}},
		"wider":                                    {[]jobEvent{pay(5, "$110,000 - $130,000", "$100,000 - $140,000")}, "a", jobPast{}},
		"pay is new":                               {[]jobEvent{pay(5, "", "$100,000 - $140,000")}, "a", jobPast{}},
		"another currency":                         {[]jobEvent{pay(5, "$100,000 - $140,000", "£110,000 - £150,000")}, "a", jobPast{}},
	} {
		if got := pastOf(test.events)[test.id]; got != test.want {
			t.Errorf("%s: %+v, want %+v", name, got, test.want)
		}
	}
}
