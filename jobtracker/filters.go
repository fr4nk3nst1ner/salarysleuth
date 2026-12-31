package main

import (
	"fmt"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
)

// ListFilter is what the page's filters choose. matches must agree with
// matchesFilters in page/list.js; TestFiltersAgree compares them.
type ListFilter struct {
	Text          string `json:"q,omitempty"`
	Category      string `json:"category,omitempty"`
	Level         string `json:"level,omitempty"`
	Certification string `json:"cert,omitempty"`
	Source        string `json:"source,omitempty"`
	MinPay        int    `json:"pay,omitempty"`
	Place         string `json:"place,omitempty"`
	Hide          string `json:"hide,omitempty"`
	MaxYears      int    `json:"years,omitempty"`     // Of experience asked for. Jobs that don't say are left out.
	Days          int    `json:"posted,omitempty"`    // Since it was posted, at most. Jobs without a date are left out.
	Clearance     string `json:"clearance,omitempty"` // "hide" or "only" jobs that need one
	Visa          string `json:"visa,omitempty"`      // "yes" for sponsors, "hide" for jobs closed to visa holders
	Skills        string `json:"skills,omitempty"`    // Separated by commas; a job must name them all.
	Remote        bool   `json:"remote,omitempty"`
	HasPay        bool   `json:"salary,omitempty"`
	Excluded      bool   `json:"excluded,omitempty"`
	International bool   `json:"international,omitempty"`
}

func (f ListFilter) shortened() ListFilter {
	for _, text := range []*string{&f.Text, &f.Category, &f.Level, &f.Certification, &f.Source, &f.Place, &f.Hide, &f.Clearance, &f.Visa} {
		*text = shorten(strings.TrimSpace(*text), maxHistoryText)
	}
	f.Skills = shortenSkills(f.Skills)
	return f
}

const maxFilterSkills = 8 // As in page/list.js.

// shortenSkills never leaves part of a name, which no job would match.
func shortenSkills(text string) string {
	var skills []string
	for _, skill := range strings.Split(text, ",") {
		if skill = strings.TrimSpace(skill); skill != "" && len(skills) < maxFilterSkills {
			skills = append(skills, shorten(skill, maxHistoryText))
		}
	}
	return strings.Join(skills, ",")
}

func (f ListFilter) matches(job TaggedJob) bool {
	title, tags := strings.ToLower(job.Job.Title), job.Tags
	switch {
	case job.Job.International && !f.International,
		tags.IsExcluded && !f.Excluded,
		f.Category != "" && !contains(tags.Categories, f.Category),
		f.Certification != "" && !contains(tags.Certifications, f.Certification),
		f.Level != "" && tags.Level != f.Level,
		f.Source != "" && job.Job.Source != f.Source,
		f.Remote && !tags.IsRemote,
		f.Days > 0 && !postedWithin(job.Job.Posted, f.Days),
		f.HasPay && (job.Job.SalaryRange == "" || job.Job.SalaryRange == noPay),
		f.MinPay > 0 && tags.PayHigh < float64(f.MinPay),
		!inPlace(job, f.Place),
		!f.matchesDetails(job.Job.Details):
		return false
	}
	for _, word := range strings.Split(f.Hide, ",") {
		if word = strings.ToLower(strings.TrimSpace(word)); word != "" && strings.Contains(title, word) {
			return false
		}
	}
	text := strings.ToLower(strings.TrimSpace(f.Text))
	return text == "" || strings.Contains(title, text) || strings.Contains(strings.ToLower(job.Job.Company), text) ||
		strings.Contains(strings.ToLower(job.Job.Location), text)
}

// postedWithin mirrors the page: both count calendar days.
func postedWithin(day string, days int) bool {
	posted, err := time.Parse(time.DateOnly, day)
	if err != nil {
		return false
	}
	today, _ := time.Parse(time.DateOnly, time.Now().Format(time.DateOnly))
	return int(today.Sub(posted).Hours()/24) <= days
}

// matchesDetails mirrors the page.
func (f ListFilter) matchesDetails(details *JobDetails) bool {
	var d JobDetails
	if details != nil {
		d = *details
	}
	for _, skill := range strings.Split(f.Skills, ",") {
		skill = strings.TrimSpace(skill)
		if skill != "" && !slices.ContainsFunc(d.Skills, func(has string) bool { return strings.EqualFold(has, skill) }) {
			return false
		}
	}
	needsClearance := d.Clearance == "active" || d.Clearance == "obtain"
	return !(f.MaxYears > 0 && (d.Years == 0 || d.Years > f.MaxYears) ||
		f.Clearance == "hide" && needsClearance ||
		f.Clearance == "only" && !needsClearance ||
		f.Visa == "yes" && d.Visa != "yes" ||
		f.Visa == "hide" && (d.Visa == "no" || d.Citizen == "citizen" || d.Citizen == "person"))
}

func contains(list []string, value string) bool {
	for _, item := range list {
		if item == value {
			return true
		}
	}
	return false
}

func stateNamed(name string) string {
	if code := stateCodes[name]; code != "" {
		return code
	}
	if code := strings.ToUpper(name); validStates[code] {
		return code
	}
	return ""
}

// inPlace mirrors the page: "Texas" and "TX" mean the state, and anything else
// is looked for in the location.
func inPlace(job TaggedJob, place string) bool {
	text := strings.ReplaceAll(strings.ToLower(strings.Join(strings.Fields(place), " ")), "d.c.", "dc")
	if text == "" {
		return true
	}
	if text == "washington dc" || text == "washington, dc" {
		text = "dc"
	}
	if state := stateNamed(text); state != "" {
		return contains(job.Tags.States, state)
	}
	location := strings.ReplaceAll(strings.ToLower(job.Job.Location), "d.c.", "dc")
	if strings.Contains(location, text) {
		return true
	}
	parts := strings.Split(text, ",")
	if len(parts) != 2 {
		return false
	}
	city, state := strings.TrimSpace(parts[0]), stateNamed(strings.TrimSpace(parts[1]))
	return city != "" && state != "" && contains(job.Tags.States, state) && strings.Contains(location, city)
}

// name describes the filter in the words the page uses.
func (f ListFilter) name(cfg *AppConfig) string {
	var parts []string
	add := func(text string) {
		if text != "" {
			parts = append(parts, text)
		}
	}
	display := func(name, id string) string {
		if name != "" {
			return name
		}
		return id
	}
	if f.Text != "" {
		add(fmt.Sprintf("“%s”", f.Text))
	}
	add(display(cfg.Filters.Categories[f.Category].DisplayName, f.Category))
	add(display(cfg.Filters.Levels[f.Level].DisplayName, f.Level))
	add(display(cfg.Filters.Certifications[f.Certification].DisplayName, f.Certification))
	add(f.Place)
	if f.Remote {
		add("remote")
	}
	if f.MinPay > 0 {
		add(fmt.Sprintf("$%dk or more", f.MinPay/1000))
	} else if f.HasPay {
		add("with pay")
	}
	if f.MaxYears > 0 {
		add(fmt.Sprintf("%d years or less", f.MaxYears))
	}
	if f.Days > 0 {
		add(fmt.Sprintf("posted in the last %d days", f.Days))
	}
	add(map[string]string{"hide": "no clearance needed", "only": "needs a clearance"}[f.Clearance])
	add(map[string]string{"yes": "sponsors visas", "hide": "open to visa holders"}[f.Visa])
	add(strings.Join(strings.FieldsFunc(f.Skills, func(r rune) bool { return r == ',' }), " and "))
	add(f.Source)
	if f.Hide != "" {
		add("without " + f.Hide)
	}
	if f.International {
		add("international too")
	}
	if len(parts) == 0 {
		return "All security jobs"
	}
	return strings.Join(parts, ", ")
}

// link is the part after the # that opens the list with this filter.
func (f ListFilter) link() string {
	values := url.Values{}
	for name, value := range map[string]string{
		"q": f.Text, "category": f.Category, "level": f.Level, "cert": f.Certification,
		"source": f.Source, "place": f.Place, "hide": f.Hide, "clearance": f.Clearance, "visa": f.Visa, "skills": f.Skills,
	} {
		if value != "" {
			values.Set(name, value)
		}
	}
	if f.MinPay > 0 {
		values.Set("pay", strconv.Itoa(f.MinPay))
	}
	if f.MaxYears > 0 {
		values.Set("years", strconv.Itoa(f.MaxYears))
	}
	if f.Days > 0 {
		values.Set("posted", strconv.Itoa(f.Days))
	}
	for name, on := range map[string]bool{"remote": f.Remote, "salary": f.HasPay, "excluded": f.Excluded, "international": f.International} {
		if on {
			values.Set(name, "1")
		}
	}
	return values.Encode()
}

type role struct {
	jobs []Job
}

var notWords = regexp.MustCompile(`[^\p{L}\p{N}+#]+`)

// newRoles groups listings of the same company and title, and keeps the roles
// whose every listing appeared after since.
func newRoles(jobs []TaggedJob, filter ListFilter, since time.Time) []role {
	words := func(text string) string {
		return strings.TrimSpace(notWords.ReplaceAllString(strings.ToLower(text), " "))
	}
	index := make(map[string]int)
	var roles []role
	for _, job := range jobs {
		if !filter.matches(job) {
			continue
		}
		key := words(job.Job.Company) + "|" + words(job.Job.Title)
		if key == "|" {
			key = "id|" + job.Job.ID
		}
		i, found := index[key]
		if !found {
			i = len(roles)
			index[key] = i
			roles = append(roles, role{})
		}
		roles[i].jobs = append(roles[i].jobs, job.Job)
	}
	var fresh []role
	for _, r := range roles {
		isNew := true
		for _, job := range r.jobs {
			isNew = isNew && job.FirstSeen.After(since)
		}
		if isNew {
			fresh = append(fresh, r)
		}
	}
	return fresh
}
