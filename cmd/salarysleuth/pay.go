package main

import (
	"bufio"
	"encoding/json"
	"io"

	"github.com/fr4nk3nst1ner/salarysleuth/internal/models"
	"github.com/fr4nk3nst1ner/salarysleuth/internal/scraper"
)

var linkedInPostedPay = scraper.LinkedInPostedPay

func streamPostedPay(in io.Reader, out io.Writer, proxyURL string) error {
	var links []string
	lines := bufio.NewScanner(in)
	for lines.Scan() {
		links = append(links, lines.Text())
	}
	if err := lines.Err(); err != nil {
		return err
	}
	encoder := json.NewEncoder(out)
	return linkedInPostedPay(links, proxyURL, func(link, pay string, details *models.JobDetails) {
		encoder.Encode(map[string]any{"url": link, "pay": pay, "details": details})
	})
}
