package scraper

import (
	"errors"
	"fmt"
	"net/http"
	"regexp"
	"strings"

	"github.com/PuerkitoBio/goquery"
	"github.com/fr4nk3nst1ner/salarysleuth/internal/client"
	"github.com/fr4nk3nst1ner/salarysleuth/internal/models"
	"github.com/fr4nk3nst1ner/salarysleuth/internal/utils"
)

const linkedinPostingURL = "https://www.linkedin.com/jobs-guest/jobs/api/jobPosting/"

var (
	postingID          = regexp.MustCompile(`^https://(?:[a-z]+\.)?linkedin\.com/jobs/view/(?:[^/?#]*-)?(\d{6,})/?(?:[?#]|$)`)
	errLinkedInRefuses = errors.New("LinkedIn is refusing requests")
	errPostingGone     = errors.New("job posting is gone")
)

func jobPostingID(link string) string {
	if match := postingID.FindStringSubmatch(link); match != nil {
		return match[1]
	}
	return link
}

// LinkedInPostedPay reads the pay and requirements from each job's own page,
// because search results rarely show them. It reports every page it could read,
// with "" when no pay is posted, and stops if LinkedIn keeps refusing.
func LinkedInPostedPay(links []string, proxyURL string, report func(link, pay string, details *models.JobDetails)) error {
	httpClient, err := linkedInClient(proxyURL)
	if err != nil {
		return err
	}
	for _, link := range links {
		match := postingID.FindStringSubmatch(link)
		if match == nil {
			continue
		}
		var facts postingFacts
		for try := 0; ; try++ {
			sourceSleep(linkedInPause(proxyURL))
			facts, err = fetchPosting(httpClient, match[1])
			if !errors.Is(err, errLinkedInRefuses) {
				break
			}
			if try == maxRetries-1 {
				return err
			}
			sourceSleep(rateLimitDelay)
		}
		if err == nil || errors.Is(err, errPostingGone) {
			report(link, facts.pay, facts.details)
		}
	}
	return nil
}

func fetchPosting(httpClient *http.Client, id string) (postingFacts, error) {
	req, err := http.NewRequest("GET", linkedinPostingURL+id, nil)
	if err != nil {
		return postingFacts{}, err
	}
	req.Header = getLinkedInHeaders("")
	resp, err := httpClient.Do(req)
	if err != nil {
		return postingFacts{}, err
	}
	defer resp.Body.Close()
	switch resp.StatusCode {
	case http.StatusOK:
	case http.StatusNotFound, http.StatusGone:
		return postingFacts{}, errPostingGone
	case http.StatusTooManyRequests, 999: // LinkedIn's own code for "blocked".
		return postingFacts{}, errLinkedInRefuses
	default:
		return postingFacts{}, fmt.Errorf("job page returned %d", resp.StatusCode)
	}
	body, err := client.ReadResponseBody(resp)
	if err != nil {
		return postingFacts{}, err
	}
	doc, err := goquery.NewDocumentFromReader(strings.NewReader(string(body)))
	if err != nil {
		return postingFacts{}, err
	}
	description := doc.Find(".show-more-less-html__markup").First()
	if description.Length() == 0 {
		return postingFacts{}, errors.New("unrecognized job page")
	}
	content, err := description.Html()
	if err != nil {
		return postingFacts{}, err
	}
	pay := utils.FindSalaryInText(doc.Find(".compensation__salary").First().Text())
	if pay == "" {
		pay = utils.FindSalaryInText(content)
	}
	return postingFacts{pay, utils.ReadDetails(content)}, nil
}
