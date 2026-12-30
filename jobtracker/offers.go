package main

import (
	"cmp"
	"encoding/json"
	"math"
	"net/http"
	"slices"
)

// JobOffer is what a visitor was offered, in yearly dollars before tax. Only
// their own account sees it.
type JobOffer struct {
	Base         float64   `json:"base"`
	Bonus        float64   `json:"bonus,omitempty"`
	BonusPercent float64   `json:"bonus_percent,omitempty"` // Of base; used instead of Bonus.
	Equity       float64   `json:"equity,omitempty"`        // The whole grant.
	Vesting      []float64 `json:"vesting,omitempty"`       // Percent each year; empty is four equal years.
	Startup      bool      `json:"startup,omitempty"`       // The shares can't be sold yet.
	SignOn       float64   `json:"sign_on,omitempty"`
	Benefits     float64   `json:"benefits,omitempty"` // What they are worth a year.
}

const (
	maxOfferAmount  = 1e9
	maxVestingYears = 10
)

func (o *JobOffer) empty() bool {
	return o.Base == 0 && o.Bonus == 0 && o.BonusPercent == 0 && o.Equity == 0 && o.SignOn == 0 && o.Benefits == 0
}

// problem says what is wrong with an offer, or nothing.
func (o *JobOffer) problem() string {
	for _, amount := range []float64{o.Base, o.Bonus, o.Equity, o.SignOn, o.Benefits} {
		if !(amount >= 0 && amount <= maxOfferAmount) {
			return "Amounts must be between $0 and $1 billion"
		}
	}
	if !(o.BonusPercent >= 0 && o.BonusPercent <= 1000) || o.BonusPercent > 0 && o.Bonus > 0 {
		return "Give the bonus as an amount or as a percentage of base"
	}
	if len(o.Vesting) > maxVestingYears {
		return "Vesting can cover up to 10 years"
	}
	total := 0.0
	for _, share := range o.Vesting {
		if !(share >= 0 && share <= 100) {
			return "Vesting needs a percentage for each year"
		}
		total += share
	}
	if len(o.Vesting) > 0 && math.Abs(total-100) > 1 { // 33, 33, 33 is meant as all of it.
		return "The vesting percentages must add up to 100"
	}
	return ""
}

// offerPosition is an offer's base pay beside what other companies post.
type offerPosition struct {
	Reason    string         `json:"reason,omitempty"` // Why there is nothing to compare with.
	Role      string         `json:"role,omitempty"`
	Level     string         `json:"level,omitempty"`
	State     string         `json:"state,omitempty"` // Empty is the whole country.
	Companies int            `json:"companies,omitempty"`
	Roles     int            `json:"roles,omitempty"`
	Low       int            `json:"low,omitempty"` // The typical posted range.
	High      int            `json:"high,omitempty"`
	Higher    int            `json:"higher"` // Companies that post a top above the base.
	Examples  []offerExample `json:"examples,omitempty"`
}

type offerExample struct {
	Company string `json:"company"`
	Title   string `json:"title"`
	Place   string `json:"place"`
	Pay     string `json:"pay"`
	URL     string `json:"url"`
}

const (
	maxOfferExamples = 5
	// Fewer than a label on a card needs: the count and the postings are shown.
	minOfferEmployers = 5
)

// positionOf compares with the same kind of role at the same level, in the
// job's state when enough companies there post pay. The nearest ranges above
// the base are the examples: they are the ones worth citing.
func positionOf(job SavedJob, cfg *AppConfig, all []*openRole) offerPosition {
	if otherCurrency.MatchString(job.Salary) {
		return offerPosition{Reason: "This job doesn't pay in US dollars, and we only compare with US postings."}
	}
	kind := slices.IndexFunc(payRoleList, func(r payRole) bool { return r.fits(job.Title) })
	if kind < 0 {
		return offerPosition{Reason: "We don't have a group of similar roles for this title."}
	}
	own := TagJob(Job{Title: job.Title, Company: job.Company, Location: job.Location}, cfg)
	var same []*openRole
	for _, role := range all {
		if payRoleList[kind].fits(role.Job.Title) && role.Tags.Level == own.Tags.Level && dollarPay(role.TaggedJob) &&
			companySlug(role.Job.Company) != companySlug(job.Company) {
			same = append(same, role)
		}
	}
	result := offerPosition{Role: lowerFirst(payRoleList[kind].Name), Level: cfg.Filters.Levels[own.Tags.Level].DisplayName}
	roles, pay := same, typicalPay(same)
	if states := statesIn(Job{Location: job.Location}); len(states) == 1 {
		if here := inState(same, states[0]); typicalPay(here).Employers >= minOfferEmployers {
			roles, pay = here, typicalPay(here)
			at := slices.IndexFunc(publicStates, func(s publicState) bool { return s.Code == states[0] })
			result.State = publicStates[at].Name
		}
	}
	if pay.Employers < minOfferEmployers {
		return offerPosition{Reason: "Too few companies post pay for this role and level to compare."}
	}
	result.Companies, result.Roles, result.Low, result.High = pay.Employers, pay.Roles, pay.Low, pay.High

	nearest := make(map[string]*openRole)
	for _, role := range roles {
		company := companySlug(role.Job.Company)
		if best := nearest[company]; role.Tags.PayHigh > job.Offer.Base && (best == nil || role.Tags.PayHigh < best.Tags.PayHigh) {
			nearest[company] = role
		}
	}
	result.Higher = len(nearest)
	var above []*openRole
	for _, role := range nearest {
		above = append(above, role)
	}
	slices.SortFunc(above, func(a, b *openRole) int {
		return cmp.Or(cmp.Compare(a.Tags.PayHigh, b.Tags.PayHigh), cmp.Compare(a.Job.Company, b.Job.Company))
	})
	for _, role := range above[:min(len(above), maxOfferExamples)] {
		result.Examples = append(result.Examples, offerExample{role.Job.Company, role.Job.Title, role.Place(), role.Job.SalaryRange, role.Job.URL})
	}
	return result
}

// handleOfferPosition is GET /api/saved/position?job_id=, for a saved job with
// an offer.
func handleOfferPosition(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}
	jobs, err := readSavedJobs(r.Header.Get("X-Auth-User"))
	if err != nil {
		storeError(w, "saved jobs", err)
		return
	}
	at := slices.IndexFunc(jobs, func(j SavedJob) bool { return j.JobID == r.URL.Query().Get("job_id") })
	if at < 0 || jobs[at].Offer == nil || jobs[at].Offer.Base == 0 {
		jsonError(w, "Save the offer's base pay first", http.StatusNotFound)
		return
	}
	site := publicPages.Load()
	if site == nil {
		jsonError(w, "Postings are still loading. Try again in a minute.", http.StatusServiceUnavailable)
		return
	}
	cfg, err := LoadConfig()
	if err != nil {
		storeError(w, "settings", err)
		return
	}
	position := positionOf(jobs[at], cfg, site.roles)
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	json.NewEncoder(w).Encode(position)
}
