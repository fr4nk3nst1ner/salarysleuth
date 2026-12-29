package utils

import (
	"regexp"
	"strings"
)

var (
	curlyQuotes = strings.NewReplacer("“", `"`, "”", `"`)
	wordEnding  = regexp.MustCompile(`(?:ing|ers|er|s)$`)
)

// SearchTerms splits a search such as `Offensive Security|"red team"`.
func SearchTerms(description string) []string {
	var terms []string
	for _, term := range strings.Split(curlyQuotes.Replace(description), "|") {
		if term = strings.TrimSpace(term); strings.Trim(term, `" `) != "" {
			terms = append(terms, term)
		}
	}
	return terms
}

// TitleMatches reports whether a job board title fits any search term. A term
// in quotes must appear as written; otherwise all of its longer words must,
// whatever their ending, so "penetration testing" finds a tester.
func TitleMatches(title, description string) bool {
	title = strings.ToLower(title)
	for _, term := range SearchTerms(strings.ToLower(description)) {
		phrase := strings.TrimSpace(strings.ReplaceAll(term, `"`, ""))
		if strings.Contains(title, phrase) {
			return true
		}
		if strings.Count(term, `"`) == 2 && strings.HasPrefix(term, `"`) && strings.HasSuffix(term, `"`) {
			continue
		}
		words, found := 0, 0
		for _, word := range strings.Fields(phrase) {
			if len(word) < 4 {
				continue
			}
			words++
			if stem := wordEnding.ReplaceAllString(word, ""); len(stem) >= 4 {
				word = stem
			}
			if strings.Contains(title, word) {
				found++
			}
		}
		if words > 0 && found == words {
			return true
		}
	}
	return false
}
