package main

import (
	"fmt"
	"github.com/fr4nk3nst1ner/salarysleuth/internal/models"
	"github.com/fr4nk3nst1ner/salarysleuth/internal/scraper"
	"github.com/fr4nk3nst1ner/salarysleuth/internal/utils"
	"strings"
)

type searchOptions struct {
	description, city, title, proxy    string
	remote, internships, topPay, debug bool
	pages, days                        int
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

// maxSourceJobs bounds a search that matches nearly everything.
const maxSourceJobs = 3000

func filterSearchResults(jobs []models.SalaryInfo, options searchOptions) []models.SalaryInfo {
	filtered := make([]models.SalaryInfo, 0, len(jobs))
	for _, job := range jobs {
		if len(filtered) == maxSourceJobs {
			break
		}
		job.International = utils.IsInternational(job.Location)
		if job.International && !options.international && options.city == "" {
			continue
		}
		if utils.IsValidJob(job.Title, job.Location, options.title, options.remote, options.internships, options.topPay, job.Company) {
			filtered = append(filtered, job)
		}
	}
	return filtered
}
func searchSource(source string, options searchOptions, progress *models.ScrapeProgress) ([]models.SalaryInfo, error) {
	source = strings.ToLower(source)
	if options.city != "" && source != "linkedin" {
		return nil, fmt.Errorf("%s does not support -city; use -source linkedin for a city search", source)
	}
	original := progress.OnResults
	if original != nil {
		progress.OnResults = func(jobs []models.SalaryInfo) { original(filterSearchResults(jobs, options)) }
		defer func() { progress.OnResults = original }()
	}
	var results []models.SalaryInfo
	var err error
	switch source {
	case "linkedin":
		results, err = scrapeLinkedIn(options.description, options.city, options.title, options.remote, options.internships, options.topPay, options.pages, options.debug, options.proxy, progress, scraper.LinkedInOptions{International: options.international, Days: options.days})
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
	return filterSearchResults(results, options), err
}
