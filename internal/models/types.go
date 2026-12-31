package models

// SalaryInfo represents salary information for a job posting
type SalaryInfo struct {
	Company     string `json:"company"`
	Title       string `json:"title"`
	Location    string `json:"location"`
	URL         string `json:"url"`
	SalaryRange string `json:"salary_range"`
	Source      string `json:"source"`
	// Posted is the day the source says it was posted, such as "2026-12-29".
	Posted string `json:"posted,omitempty"`
	// International is set for jobs that are only outside the United States.
	International bool `json:"international,omitempty"`
	// Details is nil when the description was not read or says none of it.
	Details *JobDetails `json:"details,omitempty"`
}

// JobDetails is what a job's description asks for. Empty means it doesn't say.
type JobDetails struct {
	Years     int      `json:"years,omitempty"`     // Of experience, at least.
	Clearance string   `json:"clearance,omitempty"` // "active", "obtain" (must be able to get one) or "helpful"
	Citizen   string   `json:"citizen,omitempty"`   // "citizen", "person" if permanent residents qualify too, or "export" if others can with an export authorization
	Visa      string   `json:"visa,omitempty"`      // "yes" if it sponsors, "no" if it doesn't
	Needs     []string `json:"needs,omitempty"`     // The first few requirements, shortened.
	Skills    []string `json:"skills,omitempty"`    // Named in the description, required ones first.
	Text      string   `json:"text,omitempty"`      // Which kept description it is, if they are kept.
}

func (d JobDetails) Empty() bool {
	return d.Years == 0 && d.Clearance == "" && d.Citizen == "" && d.Visa == "" && len(d.Needs) == 0 && len(d.Skills) == 0 && d.Text == ""
}

// Salary represents the salary structure from job postings
type Salary struct {
	BaseSalary struct {
		Value struct {
			MinValue float64 `json:"minValue"`
			MaxValue float64 `json:"maxValue"`
		} `json:"value"`
	} `json:"baseSalary"`
}

// ScrapeProgress represents the progress of a scraping operation
type ScrapeProgress struct {
	FoundJobs int                `json:"found_jobs"`
	OnResults func([]SalaryInfo) `json:"-"`
	Warnings  []SourceWarning    `json:"-"`
}
