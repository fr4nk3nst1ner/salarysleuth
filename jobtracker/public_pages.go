package main

import (
	"bytes"
	"cmp"
	"crypto/sha256"
	"encoding/hex"
	"encoding/xml"
	"html/template"
	"log"
	"math"
	"net/http"
	"net/url"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
	"time"
	"unicode"
	"unicode/utf8"
)

// Public pages are made ahead of time after each scan and served from memory,
// so a visit costs nothing. They need no script, and use company job boards
// only: LinkedIn's data stays out of them.

const (
	minIndexedRoles  = 5 // A company with fewer keeps its page, but search engines are asked to skip it.
	minCompanyPay    = 3 // Paid roles before a company has a typical pay.
	minPayPageRoles  = 20
	minPayPageOwners = 8
	companyRolesList = 100
	payRolesList     = 30
	trendDays        = 30
	publicPagesCheck = time.Minute
)

type payRole struct {
	ID, Name string // The name is plural, for "pay for …".
	Title    *regexp.Regexp
	Not      *regexp.Regexp
}

var notLeads = regexp.MustCompile(`(?i)\b(?:recruit\w*|sourcers?|managers?|director|head|vp|president|counsel|sales|solutions?|support|chip|silicon|asic|rtl)\b`)

var payRoleList = []payRole{
	{"security-engineer", "Security engineers", regexp.MustCompile(`(?i)\bsecurity (?:software )?engineer`), notLeads},
	{"penetration-tester", "Penetration testers and red teamers", regexp.MustCompile(`(?i)\bpen(?:etration)?[- ]?test|\bred[- ]team|\boffensive security`), notLeads},
	{"software-engineer", "Software engineers", regexp.MustCompile(`(?i)\bsoftware (?:development )?(?:engineer|developer)`), notLeads},
	{"backend-engineer", "Backend engineers", regexp.MustCompile(`(?i)\bback[- ]?end\b.*\b(?:engineer|developer)|\b(?:engineer|developer)\b.*\bback[- ]?end\b`), notLeads},
	{"frontend-engineer", "Frontend engineers", regexp.MustCompile(`(?i)\bfront[- ]?end\b.*\b(?:engineer|developer)|\b(?:engineer|developer)\b.*\bfront[- ]?end\b`), notLeads},
	{"full-stack-engineer", "Full stack engineers", regexp.MustCompile(`(?i)\bfull[- ]?stack\b`), notLeads},
	{"site-reliability-engineer", "Site reliability and DevOps engineers", regexp.MustCompile(`(?i)\bsite reliability\b|\bSRE\b|\bdev ?ops\b`), notLeads},
	{"machine-learning-engineer", "Machine learning engineers", regexp.MustCompile(`(?i)\b(?:machine learning|ML)\b.*\bengineer`), notLeads},
	{"data-scientist", "Data scientists", regexp.MustCompile(`(?i)\bdata scientist`), notLeads},
	{"data-engineer", "Data engineers", regexp.MustCompile(`(?i)\bdata engineer`), notLeads},
	{"data-analyst", "Data analysts and analytics engineers", regexp.MustCompile(`(?i)\bdata analyst|\banalytics engineer`), notLeads},
	{"product-manager", "Product managers", regexp.MustCompile(`(?i)\bproduct manager`), regexp.MustCompile(`(?i)\b(?:recruit\w*|marketing|counsel)\b`)},
	{"engineering-manager", "Engineering managers", regexp.MustCompile(`(?i)\bengineering manager|\bmanager,? (?:of )?(?:software )?engineering\b`), regexp.MustCompile(`(?i)\b(?:recruit\w*|sales)\b`)},
}

func (r payRole) fits(title string) bool {
	return r.Title.MatchString(title) && !r.Not.MatchString(title)
}

type publicPage struct {
	body    []byte
	indexed bool
}

type publicSite struct {
	pages     map[string]publicPage // By path.
	companies map[string]string     // Company name to its page.
	past      map[string]jobPast    // By job ID.
	roles     []*openRole
}

var publicPages atomic.Pointer[publicSite]

// companySlug is the company's name in its page's address.
func companySlug(name string) string {
	name = companyForm.ReplaceAllString(strings.ToLower(strings.TrimSpace(name)), "")
	return strings.Trim(notSlug.ReplaceAllString(strings.ReplaceAll(name, "&", " and "), "-"), "-")
}

var (
	companyForm = regexp.MustCompile(`,?\s+(?:inc|llc|ltd|corp|corporation|gmbh|co)\.?$`)
	notSlug     = regexp.MustCompile(`[^a-z0-9]+`)
)

func startPublicPages() {
	go func() {
		var made string
		for {
			if state := listsState(); state != made {
				if site, err := buildPublicSite(time.Now()); err != nil {
					log.Printf("Public pages not updated: %v", err)
				} else {
					publicPages.Store(site)
					made = state
				}
			}
			time.Sleep(publicPagesCheck)
		}
	}()
}

// openRole is one role of a company, however many places list it. The same title
// with other pay is another role, so a place never shows pay from elsewhere.
type openRole struct {
	TaggedJob
	Remote bool
	Areas  map[string]bool // The lists it is in.
	Places []string
	States map[string]bool
}

func (r *openRole) Pay() string {
	if r.Tags.PayHigh > 0 {
		return r.Job.SalaryRange
	}
	return ""
}

func (r *openRole) Place() string {
	switch len(r.Places) {
	case 0:
		return ""
	case 1:
		return r.Places[0]
	}
	return r.Places[0] + " and " + counted(len(r.Places)-1, "other place", "other places")
}

var usWords = regexp.MustCompile(`(?i)\bunited states\b|\bU\.S\.|\busa?\b`)

// inUS wants a sign that a job is in the United States: scans only mark the
// places abroad that they know.
func inUS(job TaggedJob) bool {
	if job.Job.International {
		return false
	}
	return len(job.Tags.States) > 0 || usWords.MatchString(job.Job.Location) || dollarPay(job) ||
		strings.EqualFold(strings.TrimSpace(job.Job.Location), "remote")
}

type companyRoles struct {
	Name, Path string
	Roles      []*openRole
}

type area struct{ ID, Name string }

func listAreas() []area {
	areas := []area{{mainList, "Security"}}
	for _, list := range readyLists {
		areas = append(areas, area{list.ID, list.Name})
	}
	return areas
}

// openRoles reads every list, and keeps what company boards post in the US.
func openRoles() (roles []*openRole, updated time.Time, err error) {
	cfg, err := LoadConfig()
	if err != nil {
		return nil, updated, err
	}
	words := func(text string) string {
		return strings.TrimSpace(notWords.ReplaceAllString(strings.ToLower(text), " "))
	}
	index := make(map[string]*openRole)
	for _, area := range listAreas() {
		var store JobStore
		if area.ID == mainList {
			store, err = readJobStore()
		} else {
			store, _, err = readyLists[slices.IndexFunc(readyLists, func(l readyList) bool { return l.ID == area.ID })].read()
		}
		if err != nil {
			return nil, updated, err
		}
		// The page names the day every board had been read by.
		for _, source := range boardSources {
			if read := store.Sources[source].LastSuccess; !read.IsZero() && (updated.IsZero() || read.Before(updated)) {
				updated = read
			}
		}
		for _, job := range TagJobs(store.Jobs, cfg) {
			if !slices.Contains(boardSources, job.Job.Source) || !inUS(job) || area.ID == mainList && job.Tags.IsExcluded || companySlug(job.Job.Company) == "" {
				continue
			}
			key := companySlug(job.Job.Company) + "|" + words(job.Job.Title) + "|" + plainPay(job.Job.SalaryRange)
			role := index[key]
			if role == nil {
				role = &openRole{TaggedJob: job, Areas: make(map[string]bool), States: make(map[string]bool)}
				index[key] = role
				roles = append(roles, role)
			}
			role.Remote = role.Remote || job.Tags.IsRemote
			role.Areas[area.ID] = true
			if job.Job.Location != "" && !slices.Contains(role.Places, job.Job.Location) {
				role.Places = append(role.Places, job.Job.Location)
			}
			for _, state := range job.Tags.States {
				role.States[state] = true
			}
		}
	}
	slices.SortStableFunc(roles, func(a, b *openRole) int {
		return cmp.Or(cmp.Compare(b.Job.Posted, a.Job.Posted), cmp.Compare(a.Job.Title, b.Job.Title))
	})
	return roles, updated, nil
}

type payGroup struct {
	Name             string
	Low, High        int
	Roles, Employers int
	Bar              payBar
}

func (g payGroup) RoleCount() string { return counted(g.Roles, "role", "roles") }

// payBar is where a range sits on a scale that other ranges share, in percent.
type payBar struct{ Start, Width int }

// payScale is where the scale of these ranges ends, in round numbers.
func payScale(top int) int {
	const step = 50000
	return (top + step - 1) / step * step
}

func barOn(scale int, pay payGroup) payBar {
	start := pay.Low * 100 / scale
	return payBar{start, max(2, pay.High*100/scale-start)}
}

// withBars draws the ranges of a page's levels on one scale.
func withBars(levels []payGroup) []payGroup {
	top := 0
	for _, level := range levels {
		top = max(top, level.High)
	}
	if top > 0 {
		for i := range levels {
			levels[i].Bar = barOn(payScale(top), levels[i])
		}
	}
	return levels
}

// typicalPay gives every employer the same weight, so one with hundreds of
// openings doesn't decide what is typical.
func typicalPay(roles []*openRole) payGroup {
	perEmployer := make(map[string]int)
	var paid []*openRole
	for _, role := range roles {
		if dollarPay(role.TaggedJob) {
			paid = append(paid, role)
			perEmployer[companySlug(role.Job.Company)]++
		}
	}
	middle := func(amount func(*openRole) float64) int {
		sorted := slices.SortedFunc(slices.Values(paid), func(a, b *openRole) int { return cmp.Compare(amount(a), amount(b)) })
		weight, half := 0.0, float64(len(perEmployer))/2
		for _, role := range sorted {
			if weight += 1 / float64(perEmployer[companySlug(role.Job.Company)]); weight >= half-1e-9 {
				return int(math.Round(amount(role)))
			}
		}
		return 0
	}
	return payGroup{
		Low:   middle(func(r *openRole) float64 { return r.Tags.PayLow }),
		High:  middle(func(r *openRole) float64 { return r.Tags.PayHigh }),
		Roles: len(paid), Employers: len(perEmployer),
	}
}

func (g payGroup) Range() string { return thousands(g.Low) + " to " + thousands(g.High) }

func thousands(amount int) string { return "$" + strconv.Itoa((amount+500)/1000) + "k" }

func counted(n int, one, many string) string {
	if n == 1 {
		return "1 " + one
	}
	return withCommas(n) + " " + many
}

func withCommas(n int) string {
	text := strconv.Itoa(n)
	for i := len(text) - 3; i > 0; i -= 3 {
		text = text[:i] + "," + text[i:]
	}
	return text
}

// payByLevel leaves out levels with too few roles to say anything.
func payByLevel(roles []*openRole, minRoles, minEmployers int) (rows []payGroup) {
	cfg, err := LoadConfig()
	if err != nil {
		return nil
	}
	levels := make(map[string][]*openRole)
	for _, role := range roles {
		if role.Tags.Level != "" {
			levels[role.Tags.Level] = append(levels[role.Tags.Level], role)
		}
	}
	for level, roles := range levels {
		if row := typicalPay(roles); row.Roles >= minRoles && row.Employers >= minEmployers {
			row.Name = cmp.Or(cfg.Filters.Levels[level].DisplayName, level)
			rows = append(rows, row)
		}
	}
	slices.SortFunc(rows, func(a, b payGroup) int {
		return cmp.Or(cmp.Compare(b.Low+b.High, a.Low+a.High), cmp.Compare(a.Name, b.Name))
	})
	return rows
}

type share struct {
	Name    string
	Percent int
}

func topSkills(roles []*openRole) (skills []share) {
	counts, naming := make(map[string]int), 0
	for _, role := range roles {
		if role.Job.Details != nil && len(role.Job.Details.Skills) > 0 {
			naming++
			for _, skill := range role.Job.Details.Skills {
				counts[skill]++
			}
		}
	}
	if naming < 10 {
		return nil
	}
	for name, count := range counts {
		if count >= 3 {
			skills = append(skills, share{name, int(math.Round(float64(count) / float64(naming) * 100))})
		}
	}
	slices.SortFunc(skills, func(a, b share) int {
		return cmp.Or(cmp.Compare(counts[b.Name], counts[a.Name]), cmp.Compare(a.Name, b.Name))
	})
	return skills[:min(len(skills), 12)]
}

type pageLink struct {
	Name, Path, Note string
}

// companyRow is a company in the directory.
type companyRow struct {
	Name, Path, Areas string
	Open, New, Remote int
	Pay               payGroup
}

func (r companyRow) OpenCount() string { return withCommas(r.Open) }

// Initials stand in for a logo: "AI" for Anduril Industries.
func (r companyRow) Initials() string { return initials(r.Name) }

func initials(name string) (letters string) {
	for _, word := range strings.Fields(name) {
		for _, letter := range word {
			if unicode.IsLetter(letter) || unicode.IsDigit(letter) {
				letters += string(unicode.ToUpper(letter))
				break
			}
		}
		if utf8.RuneCountInString(letters) == 2 {
			break
		}
	}
	return letters
}

// Tone is a company's color, always the same one.
func (r companyRow) Tone() int { return tone(r.Name) }

func tone(name string) int {
	sum := 0
	for _, letter := range name {
		sum += int(letter)
	}
	return sum % 6
}

func (r companyRow) HasPay() bool { return r.Pay.Roles >= minCompanyPay }

type pageData struct {
	Kind, Title, Description, Path, Site, Style string
	Canonical                                   string // The page this one is another order of.
	Companies                                   []companyRow
	Stats                                       []pageLink
	Scale                                       string // Where the pay bars end.
	Indexed                                     bool
	Heading, Lead, Updated                      string
	Facts                                       []string
	Pay                                         payGroup
	Levels                                      []payGroup
	Skills                                      []share
	Areas, Links, MoreLinks                     []pageLink
	Roles                                       []*openRole
	RoleCount                                   int
	ShowCompany                                 bool
	CompanyPaths                                map[string]string
}

func (d pageData) Age(day string) string { return ageOf(day, time.Now()) }

func (d pageData) Initials() string { return initials(d.Heading) }

func (d pageData) Tone() int { return tone(d.Heading) }

func (d pageData) CompanyPath(name string) string { return d.CompanyPaths[name] }

func (d pageData) PaidRoles() string { return counted(d.Pay.Roles, "role", "roles") }

func ageOf(day string, now time.Time) string {
	posted, err := time.Parse(time.DateOnly, day)
	if err != nil {
		return ""
	}
	today, _ := time.Parse(time.DateOnly, now.Format(time.DateOnly))
	switch days := int(today.Sub(posted).Hours() / 24); {
	case days <= 0:
		return "today"
	case days == 1:
		return "yesterday"
	case days < 14:
		return strconv.Itoa(days) + " days ago"
	case days < 60:
		return strconv.Itoa(days/7) + " weeks ago"
	case days < 730:
		return strconv.Itoa(days/30) + " months ago"
	default:
		return strconv.Itoa(days/365) + " years ago"
	}
}

var (
	publicTemplate  = template.Must(template.New("public").Parse(pageFile("public.html")))
	publicStyle     = pageFile("style.css")
	publicStylePath = func() string {
		sum := sha256.Sum256([]byte(publicStyle))
		return "/style-" + hex.EncodeToString(sum[:6]) + ".css"
	}()
)

func buildPublicSite(now time.Time) (*publicSite, error) {
	roles, updated, err := openRoles()
	if err != nil {
		return nil, err
	}
	site := &publicSite{pages: make(map[string]publicPage), companies: make(map[string]string), roles: roles}
	companies := make(map[string]*companyRoles)
	for _, role := range roles {
		slug := companySlug(role.Job.Company)
		if companies[slug] == nil {
			companies[slug] = &companyRoles{Name: role.Job.Company, Path: "/company/" + slug}
		}
		companies[slug].Roles = append(companies[slug].Roles, role)
		site.companies[role.Job.Company] = "/company/" + slug
	}
	if site.past, err = recordedPast(); err != nil {
		log.Printf("Past of jobs not shown: %v", err)
	}
	address := siteURL()
	var failed error
	add := func(page pageData) {
		page.Site, page.Style, page.CompanyPaths = address, publicStylePath, site.companies
		if !updated.IsZero() {
			page.Updated = updated.Format("January 2, 2006")
		}
		var body bytes.Buffer
		if err := publicTemplate.Execute(&body, page); err != nil {
			failed = err
			return
		}
		site.pages[page.Path] = publicPage{body.Bytes(), page.Indexed}
	}
	trends := companyTrends(now)
	var directory []companyRow
	for slug, company := range companies {
		page := companyPage(company, trends[slug], now)
		add(page)
		if page.Indexed {
			directory = append(directory, directoryRow(company, now))
		}
	}
	addDirectory(directory, add)
	addPayPages(roles, add)
	return site, failed
}

const scopeNote = "Only the security, software, DevOps, data and product roles we track in the United States are counted, not all of a company's hiring."

// directoryOrders are the ways to sort the directory. Each is its own page, as
// these pages have no script.
var directoryOrders = []struct {
	Path, Name string
	Compare    func(a, b companyRow) int
}{
	{"/companies", "Most open roles", func(a, b companyRow) int { return cmp.Compare(b.Open, a.Open) }},
	{"/companies/pay", "Highest pay", func(a, b companyRow) int {
		middle := func(r companyRow) int {
			if !r.HasPay() {
				return 0
			}
			return r.Pay.Low + r.Pay.High
		}
		return cmp.Compare(middle(b), middle(a))
	}},
	{"/companies/new", "Most new roles", func(a, b companyRow) int { return cmp.Compare(b.New, a.New) }},
	{"/companies/names", "A to Z", func(a, b companyRow) int { return 0 }},
}

func directoryRow(company *companyRoles, now time.Time) companyRow {
	row := companyRow{Name: company.Name, Path: company.Path, Open: len(company.Roles), Pay: typicalPay(company.Roles)}
	for _, role := range company.Roles {
		if postedLately(role, now) {
			row.New++
		}
		if role.Remote {
			row.Remote++
		}
	}
	type count struct {
		name  string
		roles int
	}
	var counts []count
	for _, area := range listAreas() {
		found := count{name: area.Name}
		for _, role := range company.Roles {
			if role.Areas[area.ID] {
				found.roles++
			}
		}
		if found.roles > 0 {
			counts = append(counts, found)
		}
	}
	slices.SortStableFunc(counts, func(a, b count) int { return cmp.Compare(b.roles, a.roles) })
	var names []string
	for _, found := range counts[:min(len(counts), 3)] {
		names = append(names, found.name)
	}
	row.Areas = strings.Join(names, ", ")
	return row
}

func postedLately(role *openRole, now time.Time) bool {
	posted, err := time.Parse(time.DateOnly, role.Job.Posted)
	return err == nil && now.Sub(posted) < trendDays*24*time.Hour
}

func addDirectory(rows []companyRow, add func(pageData)) {
	if len(rows) == 0 {
		return
	}
	open, recent, top := 0, 0, 0
	for _, row := range rows {
		open, recent = open+row.Open, recent+row.New
		if row.HasPay() {
			top = max(top, row.Pay.High)
		}
	}
	top = payScale(top)
	for i := range rows {
		if row := &rows[i]; row.HasPay() {
			row.Pay.Bar = barOn(top, row.Pay)
		}
	}
	stats := []pageLink{{Name: "companies", Note: withCommas(len(rows))}, {Name: "open roles", Note: withCommas(open)},
		{Name: "posted in the last " + strconv.Itoa(trendDays) + " days", Note: withCommas(recent)}}
	for _, order := range directoryOrders {
		sorted := slices.SortedFunc(slices.Values(rows), func(a, b companyRow) int {
			return cmp.Or(order.Compare(a, b), cmp.Compare(strings.ToLower(a.Name), strings.ToLower(b.Name)))
		})
		page := pageData{Kind: "companies", Path: order.Path, Canonical: directoryOrders[0].Path, Indexed: order.Path == directoryOrders[0].Path,
			Title: "Companies hiring in tech and security", Heading: "Companies hiring",
			Description: "What companies pay, what they ask for and how many tech and security roles they have open, from their own job boards.",
			Lead:        "Open US roles in security, software, DevOps, data and product, from each company's own job board.",
			Companies:   sorted, Stats: stats}
		if top > 0 {
			page.Scale = thousands(top)
		}
		for _, other := range directoryOrders {
			page.Links = append(page.Links, pageLink{Name: other.Name, Path: other.Path})
		}
		add(page)
	}
}

func companyPage(company *companyRoles, trend *companyTrend, now time.Time) pageData {
	roles, name := company.Roles, company.Name
	pay := typicalPay(roles)
	page := pageData{
		Kind: "company", Path: company.Path, Indexed: len(roles) >= minIndexedRoles,
		Title: name + " jobs and pay", Heading: name, Pay: pay,
		Lead:   counted(len(roles), "open role", "open roles") + " on " + name + "'s own job board. " + scopeNote,
		Levels: withBars(payByLevel(roles, 3, 1)), Skills: topSkills(roles), Roles: roles[:min(len(roles), companyRolesList)], RoleCount: len(roles),
	}
	page.Description = name + " has " + counted(len(roles), "open tech or security role", "open tech and security roles") + "."
	if pay.Roles >= minCompanyPay {
		page.Description += " Posted pay is typically " + pay.Range() + " a year."
	}
	var recent, remote, described, sponsors, refuses, clearance int
	for _, role := range roles {
		if postedLately(role, now) {
			recent++
		}
		if role.Remote {
			remote++
		}
		if d := role.Job.Details; d != nil {
			described++
			switch d.Visa {
			case "yes":
				sponsors++
			case "no":
				refuses++
			}
			if d.Clearance == "active" || d.Clearance == "obtain" {
				clearance++
			}
		}
	}
	page.Stats = []pageLink{{Name: "open roles", Note: withCommas(len(roles))}, {Name: "posted in the last " + strconv.Itoa(trendDays) + " days", Note: withCommas(recent)},
		{Name: "post pay", Note: strconv.Itoa(pay.Roles*100/len(roles)) + "%"}}
	if remote > 0 {
		page.Stats = append(page.Stats, pageLink{Name: "remote", Note: withCommas(remote)})
	}
	if trend != nil {
		page.Facts = append(page.Facts, "In the last "+strconv.Itoa(trendDays)+" days, "+counted(trend.opened, "listing", "listings")+" opened and "+withCommas(trend.closed)+" closed")
	}
	of := " of " + counted(described, "description we read", "descriptions we read")
	if sponsors > 0 {
		page.Facts = append(page.Facts, withCommas(sponsors)+of+" say the company sponsors visas")
	}
	if refuses > 0 {
		page.Facts = append(page.Facts, withCommas(refuses)+of+" say there is no visa sponsorship")
	}
	if clearance > 0 {
		page.Facts = append(page.Facts, withCommas(clearance)+of+" ask for a security clearance, held or obtainable")
	}
	for _, area := range listAreas() {
		count := 0
		for _, role := range roles {
			if role.Areas[area.ID] {
				count++
			}
		}
		if count > 0 {
			hash := url.Values{"q": {name}}
			if area.ID != mainList {
				hash.Set("list", area.ID)
			}
			page.Areas = append(page.Areas, pageLink{Name: area.Name, Path: "/#" + hash.Encode()})
		}
	}
	return page
}

func addPayPages(all []*openRole, add func(pageData)) {
	var index []pageLink
	type rolePage struct {
		role   payRole
		roles  []*openRole
		states []pageLink
	}
	var pages []rolePage
	for _, role := range payRoleList {
		var roles []*openRole
		for _, open := range all {
			if role.fits(open.Job.Title) {
				roles = append(roles, open)
			}
		}
		pay := typicalPay(roles)
		if !enoughForPayPage(pay) {
			continue
		}
		page := rolePage{role: role, roles: roles}
		for _, state := range publicStates {
			if pay := typicalPay(inState(roles, state.Code)); enoughForPayPage(pay) {
				page.states = append(page.states, pageLink{state.Name, "/pay/" + role.ID + "/" + state.Slug, pay.Range()})
			}
		}
		pages = append(pages, page)
		index = append(index, pageLink{role.Name, "/pay/" + role.ID, pay.Range()})
	}
	for _, page := range pages {
		others := slices.DeleteFunc(slices.Clone(index), func(l pageLink) bool { return l.Path == "/pay/"+page.role.ID })
		add(payPage(page.role, page.roles, "", "/pay/"+page.role.ID, page.states, others))
		for _, state := range publicStates {
			path := "/pay/" + page.role.ID + "/" + state.Slug
			if slices.ContainsFunc(page.states, func(l pageLink) bool { return l.Path == path }) {
				near := append([]pageLink{{"United States", "/pay/" + page.role.ID, typicalPay(page.roles).Range()}},
					slices.DeleteFunc(slices.Clone(page.states), func(l pageLink) bool { return l.Path == path })...)
				add(payPage(page.role, inState(page.roles, state.Code), state.Name, path, near, others))
			}
		}
	}
	if len(index) > 0 {
		add(pageData{Kind: "links", Path: "/pay", Indexed: true, Title: "What tech and security jobs pay", Heading: "What jobs pay",
			Description: "Typical posted pay for tech and security roles in the United States, by role, level and state.",
			Lead:        "Typical yearly pay in open US job ads that post it, from companies' own job boards.", Links: index})
	}
}

func enoughForPayPage(pay payGroup) bool {
	return pay.Roles >= minPayPageRoles && pay.Employers >= minPayPageOwners
}

func inState(roles []*openRole, code string) (here []*openRole) {
	for _, role := range roles {
		if role.States[code] {
			here = append(here, role)
		}
	}
	return here
}

func payPage(role payRole, roles []*openRole, state, path string, places, others []pageLink) pageData {
	pay, where := typicalPay(roles), "the United States"
	if state != "" {
		where = state
	}
	page := pageData{
		Kind: "pay", Path: path, Indexed: true, Pay: pay, ShowCompany: true,
		Title: role.Name + " pay in " + where, Heading: role.Name + " in " + where + ": posted pay",
		Levels: withBars(payByLevel(roles, minPayRoles, minPayCompanies)), Skills: topSkills(roles), Links: places, MoreLinks: others, RoleCount: len(roles),
	}
	page.Description = "Job ads for " + lowerFirst(role.Name) + " in " + where + " typically post " + pay.Range() + " a year, from " + counted(pay.Roles, "role", "roles") + " at " + counted(pay.Employers, "employer", "employers") + "."
	employers, shown := make(map[string][]*openRole), make(map[string]int)
	for _, open := range roles {
		slug := companySlug(open.Job.Company)
		employers[slug] = append(employers[slug], open)
		if open.Pay() != "" && shown[slug] < 3 && len(page.Roles) < payRolesList {
			shown[slug]++
			page.Roles = append(page.Roles, open)
		}
	}
	for slug, roles := range employers {
		link := pageLink{roles[0].Job.Company, "/company/" + slug, counted(len(roles), "role", "roles")}
		if pay := typicalPay(roles); pay.Roles > 0 {
			link.Note += ", " + pay.Range()
		}
		page.Areas = append(page.Areas, link)
	}
	slices.SortFunc(page.Areas, func(a, b pageLink) int {
		slug := func(l pageLink) string { return strings.TrimPrefix(l.Path, "/company/") }
		return cmp.Or(cmp.Compare(len(employers[slug(b)]), len(employers[slug(a)])), cmp.Compare(a.Name, b.Name))
	})
	page.Areas = page.Areas[:min(len(page.Areas), 24)]
	return page
}

func lowerFirst(text string) string { return strings.ToLower(text[:1]) + text[1:] }

type publicState struct{ Code, Name, Slug string }

// publicStates has one name for each state, in order.
var publicStates = func() (states []publicState) {
	names := make(map[string]string)
	for name, code := range stateCodes {
		if len(name) > len(names[code]) || len(name) == len(names[code]) && name < names[code] {
			names[code] = name // "district of columbia" over "washington dc".
		}
	}
	for code, name := range names {
		words := strings.Fields(name)
		for i, word := range words {
			if word != "of" {
				words[i] = strings.ToUpper(word[:1]) + word[1:]
			}
		}
		states = append(states, publicState{code, strings.Join(words, " "), companySlug(name)})
	}
	slices.SortFunc(states, func(a, b publicState) int { return cmp.Compare(a.Name, b.Name) })
	return states
}()

type companyTrend struct{ opened, closed int }

// companyTrends counts what opened and closed in the last 30 days, for companies
// whose lists all have a record that goes back that far.
func companyTrends(now time.Time) map[string]*companyTrend {
	names, _ := filepath.Glob(filepath.Join(jobEventsFolder(), "*.jsonl")) // Sorted.
	since := now.AddDate(0, 0, -trendDays)
	started := make(map[string]time.Time)
	changed := map[string]map[string]bool{jobOpened: {}, jobClosed: {}} // Once for each job, in however many lists.
	trends, tooNew := make(map[string]*companyTrend), make(map[string]bool)
	for _, name := range names {
		data, err := readJobEvents(name)
		if err != nil {
			return nil
		}
		events, _ := decodeJobEvents(data)
		for _, event := range events {
			if started[event.List].IsZero() {
				started[event.List] = event.Time
			}
			if !slices.Contains(boardSources, event.Source) || event.International {
				continue
			}
			slug := companySlug(event.Company)
			if started[event.List].After(since) {
				tooNew[slug] = true // Part of its jobs would be missing.
				continue
			}
			if trends[slug] == nil {
				trends[slug] = &companyTrend{}
			}
			if event.Time.Before(since) || changed[event.Event] == nil || changed[event.Event][event.ID] {
				continue
			}
			// A list that starts covering more finds old jobs, which didn't open now.
			if event.Event == jobOpened && event.Posted != "" && event.Posted < since.Format(time.DateOnly) {
				continue
			}
			changed[event.Event][event.ID] = true
			if event.Event == jobOpened {
				trends[slug].opened++
			} else {
				trends[slug].closed++
			}
		}
	}
	for slug := range tooNew {
		delete(trends, slug)
	}
	return trends
}

func handlePublicPage(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}
	site := publicPages.Load()
	if site == nil {
		w.Header().Set("Retry-After", "30")
		http.Error(w, "These pages are being prepared. Try again in a moment.", http.StatusServiceUnavailable)
		return
	}
	path := strings.TrimSuffix(r.URL.Path, "/")
	page, found := site.pages[path]
	if !found {
		// Too few jobs in a state: the national page says more.
		if role, state, ok := strings.Cut(strings.TrimPrefix(path, "/pay/"), "/"); ok && strings.HasPrefix(path, "/pay/") && slices.ContainsFunc(publicStates, func(s publicState) bool { return s.Slug == state }) {
			if _, national := site.pages["/pay/"+role]; national {
				http.Redirect(w, r, "/pay/"+role, http.StatusFound)
				return
			}
		}
		publicHeaders(w)
		w.WriteHeader(http.StatusNotFound)
		publicTemplate.Execute(w, pageData{Kind: "missing", Title: "Page not found", Heading: "Page not found", Style: publicStylePath,
			Lead: "We have no page here. A company's page goes away when it has no open roles in the lists we track."})
		return
	}
	if path != r.URL.Path {
		http.Redirect(w, r, path, http.StatusMovedPermanently)
		return
	}
	if r.Method == http.MethodGet {
		countPublicPage(r)
	}
	publicHeaders(w)
	w.Header().Set("Cache-Control", "public, max-age=600")
	w.Write(page.body)
}

func publicHeaders(w http.ResponseWriter) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Content-Security-Policy", "default-src 'none'; style-src 'self' https://fonts.googleapis.com; font-src https://fonts.gstatic.com; img-src data:; base-uri 'none'; form-action 'none'; frame-ancestors 'none'")
	w.Header().Set("X-Content-Type-Options", "nosniff")
}

// countPublicPage counts views, and which search engine sent them.
func countPublicPage(r *http.Request) {
	if _, wait, _ := publicUsage.take(time.Now(), addressRules("count", clientAddress(r), 120, time.Hour)); wait > 0 {
		return
	}
	var user User
	if signedIn := authenticateRequest(r); signedIn != nil {
		user = *signedIn
	}
	from := ""
	if referrer, err := url.Parse(r.Referer()); err == nil && referrer.Hostname() != "" {
		from = cameFrom(referrer.Hostname(), r.Host)
	}
	countUse(r, user, countPages, from)
}

func handlePublicStyle(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "text/css; charset=utf-8")
	if r.URL.Path == publicStylePath {
		w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
	} else {
		w.Header().Set("Cache-Control", "no-store")
	}
	w.Write([]byte(publicStyle))
}

func handleRobots(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	text := "User-agent: *\nAllow: " + mainListAddress + "\nDisallow: /api/\nDisallow: /login\nDisallow: /logout\nDisallow: /email/\n"
	if address := siteURL(); address != "" {
		text += "\nSitemap: " + address + "/sitemap.xml\n"
	}
	w.Write([]byte(text))
}

func handleSitemap(w http.ResponseWriter, r *http.Request) {
	site := publicPages.Load()
	address := siteURL()
	if site == nil || address == "" {
		http.NotFound(w, r)
		return
	}
	type entry struct {
		Address string `xml:"loc"`
	}
	entries := []entry{{address + "/"}}
	for path, page := range site.pages {
		if page.indexed {
			entries = append(entries, entry{address + path})
		}
	}
	slices.SortFunc(entries, func(a, b entry) int { return cmp.Compare(a.Address, b.Address) })
	w.Header().Set("Content-Type", "application/xml; charset=utf-8")
	w.Write([]byte(xml.Header))
	xml.NewEncoder(w).Encode(struct {
		XMLName xml.Name `xml:"http://www.sitemaps.org/schemas/sitemap/0.9 urlset"`
		Entries []entry  `xml:"url"`
	}{Entries: entries})
}
