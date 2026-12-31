package main

import (
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync"

	"gopkg.in/yaml.v3"
)

// AppConfig represents the application configuration
type AppConfig struct {
	Scraper  ScraperConfig  `yaml:"scraper"`
	Telegram TelegramConfig `yaml:"telegram"`
	Filters  FiltersConfig  `yaml:"filters"`
	Display  DisplayConfig  `yaml:"display"`
}

type ScraperConfig struct {
	Pages       int    `yaml:"pages"`
	Description string `yaml:"description"`
}

type TelegramConfig struct {
	BotToken string `yaml:"bot_token"` // Prefer TELEGRAM_BOT_TOKEN env var
	ChatID   string `yaml:"chat_id"`   // Prefer TELEGRAM_CHAT_ID env var
	Enabled  bool   `yaml:"enabled"`
}

type FiltersConfig struct {
	Categories     map[string]CategoryConfig `yaml:"categories"`
	Levels         map[string]CategoryConfig `yaml:"levels"`
	Certifications map[string]CategoryConfig `yaml:"certifications"`
	Remote         CategoryConfig            `yaml:"remote"`
	Exclude        ExcludeConfig             `yaml:"exclude"`
}

type CategoryConfig struct {
	Keywords    []string `yaml:"keywords"`
	DisplayName string   `yaml:"display_name"`
}

type ExcludeConfig struct {
	Keep           []string `yaml:"keep"` // Titles with these always stay.
	DefensiveRoles []string `yaml:"defensive_roles"`
	NonSecurity    []string `yaml:"non_security"`
	Compliance     []string `yaml:"compliance"`
}

type DisplayConfig struct {
	ShowAllJobs    bool                 `yaml:"show_all_jobs"`
	DefaultFilters DefaultFiltersConfig `yaml:"default_filters"`
	PageSize       int                  `yaml:"page_size"`
	DefaultSort    string               `yaml:"default_sort"`
}

type DefaultFiltersConfig struct {
	Categories     []string `yaml:"categories"`
	Levels         []string `yaml:"levels"`
	Certifications []string `yaml:"certifications"`
	RemoteOnly     bool     `yaml:"remote_only"`
}

// JobTags represents the tags applied to a job
type JobTags struct {
	Categories     []string `json:"categories"`
	Level          string   `json:"level"`
	Certifications []string `json:"certifications"`
	IsRemote       bool     `json:"is_remote"`
	IsExcluded     bool     `json:"is_excluded"`
	ExcludeReason  string   `json:"exclude_reason,omitempty"`
	States         []string `json:"states,omitempty"` // US states, as two-letter codes.
	PayLow         float64  `json:"pay_low,omitempty"`
	PayHigh        float64  `json:"pay_high,omitempty"`

	// How the pay compares with similar jobs; see rankPay.
	PayRank      int    `json:"pay_rank,omitempty"`  // 1 to 99.
	PayGroup     string `json:"pay_group,omitempty"` // The specialty compared with, or empty for the whole level.
	PayEmployers int    `json:"pay_employers,omitempty"`

	CompanyPage string   `json:"company_page,omitempty"` // Its public page, if it has one.
	Past        *jobPast `json:"past,omitempty"`
}

// TaggedJob represents a job with its tags
type TaggedJob struct {
	Job  Job     `json:"job"`
	Tags JobTags `json:"tags"`
}

var appConfig *AppConfig
var appConfigMu sync.Mutex

// LoadConfig loads the configuration from config.yaml
func LoadConfig() (*AppConfig, error) {
	appConfigMu.Lock()
	defer appConfigMu.Unlock()
	if appConfig != nil {
		return appConfig, nil
	}

	configPath := findConfigPath()

	data, err := os.ReadFile(configPath)
	if err != nil {
		// Return default config if file not found
		return defaultConfig(), nil
	}

	var cfg AppConfig
	if err := yaml.Unmarshal(data, &cfg); err != nil {
		return nil, err
	}

	appConfig = &cfg
	return appConfig, nil
}

func findConfigPath() string {
	// Check various locations for config.yaml
	paths := []string{
		"config.yaml",
		filepath.Join(config.DataDir, "..", "config.yaml"),
		"/app/salarysleuth/jobtracker/config.yaml",
		"/app/config.yaml",
	}

	for _, p := range paths {
		if _, err := os.Stat(p); err == nil {
			return p
		}
	}

	return "config.yaml"
}

var defaultConfig = sync.OnceValue(getDefaultConfig)

func getDefaultConfig() *AppConfig {
	return &AppConfig{
		Scraper: ScraperConfig{
			Pages:       20,
			Description: "Offensive Security",
		},
		Telegram: TelegramConfig{
			Enabled: true,
		},
		Filters: FiltersConfig{
			Categories: map[string]CategoryConfig{
				"penetration_testing": {
					Keywords:    []string{"penetration test", "pentest", "pen test", "ethical hack"},
					DisplayName: "Penetration Testing",
				},
				"red_team": {
					Keywords:    []string{"red team", "adversary", "purple team"},
					DisplayName: "Red Team",
				},
				"appsec": {
					Keywords:    []string{"appsec", "application security", "product security"},
					DisplayName: "AppSec",
				},
				"offensive_security": {
					Keywords:    []string{"offensive security", "offensive"},
					DisplayName: "Offensive Security",
				},
				"security_research": {
					Keywords:    []string{"security research", "vulnerability research", "exploit"},
					DisplayName: "Security Research",
				},
			},
			Levels: map[string]CategoryConfig{
				"management": {
					Keywords:    []string{"manager", "head of", "lead", "director"},
					DisplayName: "Management/Lead",
				},
				"senior": {
					Keywords:    []string{"senior", "sr.", "sr ", "staff", "principal"},
					DisplayName: "Senior IC",
				},
				"mid": {
					Keywords:    []string{"ii", "iii"},
					DisplayName: "Mid-Level",
				},
				"junior": {
					Keywords:    []string{"junior", "jr.", "entry", "associate", "intern"},
					DisplayName: "Junior/Entry",
				},
			},
			Certifications: map[string]CategoryConfig{
				"oscp": {
					Keywords:    []string{"oscp"},
					DisplayName: "OSCP",
				},
				"osce": {
					Keywords:    []string{"osce", "oswe", "osep"},
					DisplayName: "OSCE/OSWE/OSEP",
				},
			},
			Remote: CategoryConfig{
				Keywords:    []string{"remote", "work from home"},
				DisplayName: "Remote",
			},
			Exclude: ExcludeConfig{
				Keep: []string{"security engineer", "information security officer", "red team"},
				NonSecurity: []string{"recruiter", "sales", "marketing", "customer success", "account executive", "account director", "account manager",
					"counsel", "government affairs", "national security", "security officer", "security guard", "security operator", "physical security", "protective"},
			},
		},
		Display: DisplayConfig{
			ShowAllJobs: true,
			PageSize:    50,
			DefaultSort: "newest",
		},
	}
}

func titleHas(titleLower string, words []string) bool {
	for _, word := range words {
		if strings.Contains(titleLower, strings.ToLower(word)) {
			return true
		}
	}
	return false
}

// A product manager manages a product; "Manager, Product Management" is still a manager.
var productManager = regexp.MustCompile(`\bproduct (?:manager|management|owner)s?\b`)

var internTitle = regexp.MustCompile(`(?i)\b(?:intern|internship|co-?op)s?\b`)

var levelWords sync.Map // Keyword to its pattern.

// hasWord finds a level's keyword as a word of its own, or with an ending as in
// "leads" and "leader": the 2 of "2027" and the intern of "Internal" are neither.
func hasWord(title, keyword string) bool {
	keyword = strings.TrimSpace(keyword)
	if keyword == "" {
		return false
	}
	pattern, ok := levelWords.Load(keyword)
	if !ok {
		end := `(?:s|er|ers)?(?:$|[^\p{L}\p{N}])`
		if last := keyword[len(keyword)-1]; last == '.' {
			end = ""
		}
		pattern, _ = levelWords.LoadOrStore(keyword, regexp.MustCompile(`(?:^|[^\p{L}\p{N}])`+regexp.QuoteMeta(keyword)+end))
	}
	return pattern.(*regexp.Regexp).MatchString(title)
}

// TagJob applies tags to a job based on configuration
func TagJob(job Job, cfg *AppConfig) TaggedJob {
	titleLower := strings.ToLower(job.Title)
	locationLower := strings.ToLower(job.Location)

	tags := JobTags{
		Categories:     []string{},
		Certifications: []string{},
	}

	// Check categories
	for catID, cat := range cfg.Filters.Categories {
		for _, kw := range cat.Keywords {
			if strings.Contains(titleLower, strings.ToLower(kw)) {
				tags.Categories = append(tags.Categories, catID)
				break
			}
		}
	}

	sort.Strings(tags.Categories) // The same each time, so an unchanged list stays the same.

	// Executive, management, senior IC, mid, junior; other custom levels follow by ID.
	levelTitle := productManager.ReplaceAllString(titleLower, "product")
	levelIDs := []string{"executive", "management", "senior", "mid", "junior"}
	var custom []string
	for id := range cfg.Filters.Levels {
		if id != "executive" && id != "management" && id != "senior" && id != "mid" && id != "junior" {
			custom = append(custom, id)
		}
	}
	sort.Strings(custom)
	levelIDs = append(levelIDs, custom...)
	if _, ok := cfg.Filters.Levels["junior"]; ok && internTitle.MatchString(titleLower) {
		levelIDs, tags.Level = nil, "junior" // Whatever else the title says.
	}
	for _, levelID := range levelIDs {
		level := cfg.Filters.Levels[levelID]
		for _, kw := range level.Keywords {
			if hasWord(levelTitle, strings.ToLower(kw)) {
				tags.Level = levelID
				break
			}
		}
		if tags.Level != "" {
			break
		}
	}

	// Default to mid-level if no level detected
	if tags.Level == "" {
		tags.Level = "mid"
	}

	// Check certifications
	for certID, cert := range cfg.Filters.Certifications {
		for _, kw := range cert.Keywords {
			if strings.Contains(titleLower, strings.ToLower(kw)) {
				tags.Certifications = append(tags.Certifications, certID)
				break
			}
		}
	}

	sort.Strings(tags.Certifications)

	// Check remote
	for _, kw := range cfg.Filters.Remote.Keywords {
		kw = strings.ToLower(kw)
		// In a title it is the kind of system, not where the work is.
		inTitle := kw != "distributed" && strings.Contains(titleLower, kw)
		if inTitle || strings.Contains(locationLower, kw) {
			tags.IsRemote = true
			break
		}
	}

	// Check exclusions
	exclude := cfg.Filters.Exclude
	if !titleHas(titleLower, exclude.Keep) {
		switch {
		case titleHas(titleLower, exclude.DefensiveRoles):
			tags.IsExcluded, tags.ExcludeReason = true, "Defensive role"
		case titleHas(titleLower, exclude.NonSecurity):
			tags.IsExcluded, tags.ExcludeReason = true, "Non-security role"
		case titleHas(titleLower, exclude.Compliance):
			tags.IsExcluded, tags.ExcludeReason = true, "Compliance/GRC role"
		}
	}

	tagged := TaggedJob{Job: job, Tags: tags}
	tagged.readFacts()
	return tagged
}

// hideDescription takes out which kept description a job has, before visitors
// see it. The saved details stay as they are.
func hideDescription(job *Job) {
	if job.Details != nil && job.Details.Text != "" {
		details := *job.Details
		details.Text = ""
		job.Details = &details
	}
}

// TagJobs applies tags to all jobs
func TagJobs(jobs []Job, cfg *AppConfig) []TaggedJob {
	tagged := make([]TaggedJob, 0, len(jobs))
	for _, job := range jobs {
		hideDescription(&job)
		tagged = append(tagged, TagJob(job, cfg))
	}
	return tagged
}
