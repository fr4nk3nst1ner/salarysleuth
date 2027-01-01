package main

import (
	"fmt"
	"github.com/fr4nk3nst1ner/salarysleuth/internal/models"
	"github.com/fr4nk3nst1ner/salarysleuth/internal/scraper"
	"github.com/fr4nk3nst1ner/salarysleuth/internal/utils"
	"strings"
	"time"
)

type searchOptions struct {
	description, city, title, proxy    string
	remote, internships, topPay, debug bool
	pages, days, recentDays            int
	maxJobs                            int // 0 for defaultMaxJobs.
	international                      bool
}

var (
	scrapeLinkedIn   = scraper.ScrapeLinkedIn
	scrapeGreenhouse = scraper.ScrapeGreenhouse
	scrapeLever      = scraper.ScrapeLever
	scrapeAshby      = scraper.ScrapeAshby
	scrapeMonster    = scraper.ScrapeMonster
	scrapeIndeed     = scraper.ScrapeIndeed
)

// defaultMaxJobs bounds a search that matches nearly everything.
const defaultMaxJobs = 3000

// filterSearchResults also says how many fitting jobs were over the limit.
func filterSearchResults(jobs []models.SalaryInfo, options searchOptions) (filtered []models.SalaryInfo, over int) {
	limit := options.maxJobs
	if limit <= 0 {
		limit = defaultMaxJobs
	}
	filtered = make([]models.SalaryInfo, 0, len(jobs))
	for _, job := range jobs {
		job.International = utils.IsInternational(job.Location)
		if job.International && !options.international && options.city == "" {
			continue
		}
		if !utils.IsValidJob(job.Title, job.Location, options.title, options.remote, options.internships, options.topPay, job.Company) {
			continue
		}
		if len(filtered) == limit {
			over++
			continue
		}
		filtered = append(filtered, job)
	}
	return filtered, over
}

func searchSource(source string, options searchOptions, progress *models.ScrapeProgress) ([]models.SalaryInfo, error) {
	source = strings.ToLower(source)
	if options.city != "" && source != "linkedin" {
		return nil, fmt.Errorf("%s does not support -city; use -source linkedin for a city search", source)
	}
	original := progress.OnResults
	if original != nil {
		progress.OnResults = func(jobs []models.SalaryInfo) {
			filtered, _ := filterSearchResults(jobs, options)
			original(filtered)
		}
		defer func() { progress.OnResults = original }()
	}
	var results []models.SalaryInfo
	var err error
	switch source {
	case "linkedin":
		results, err = scrapeLinkedIn(options.description, options.city, options.title, options.remote, options.internships, options.topPay, options.pages, options.debug, options.proxy, progress, scraper.LinkedInOptions{International: options.international, Days: options.days, Recent: options.recentDays, Turn: int(time.Now().Unix() / (24 * 60 * 60))})
	case "greenhouse":
		results, err = scrapeGreenhouse(options.description, options.pages, options.debug, options.proxy, progress, options.topPay)
	case "lever":
		results, err = scrapeLever(options.description, options.pages, options.debug, options.proxy, progress, options.topPay)
	case "ashby":
		results, err = scrapeAshby(options.description, options.pages, options.debug, options.proxy, progress, options.topPay)
	case "monster":
		results, err = scrapeMonster(options.description, options.pages, options.debug, options.proxy, progress, options.topPay)
	case "indeed":
		results, err = scrapeIndeed(options.description, options.pages, options.debug, options.proxy, progress, options.topPay)
	default:
		return nil, fmt.Errorf("unsupported source")
	}
	filtered, over := filterSearchResults(results, options)
	if over > 0 && err == nil {
		// Left-out jobs must not look closed.
		err = fmt.Errorf("%d jobs over the limit of one search: %w", over, &models.CoverageError{Completed: len(filtered), Failed: over})
	}
	return filtered, err
}
