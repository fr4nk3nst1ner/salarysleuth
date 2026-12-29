package utils

import "strings"

// SearchTerms splits a search such as `Offensive Security|"red team"`.
func SearchTerms(description string) []string {
	var terms []string
	for _, term := range strings.Split(description, "|") {
		if term = strings.TrimSpace(term); term != "" {
			terms = append(terms, term)
		}
	}
	return terms
}

// TitleMatches reports whether a job board title fits any search term. A quoted
// term must appear as written; otherwise all of its longer words must appear.
func TitleMatches(title, description string) bool {
	title = strings.ToLower(title)
	for _, term := range SearchTerms(strings.ToLower(description)) {
		phrase := strings.Trim(term, `"`)
		if strings.Contains(title, phrase) {
			return true
		}
		if phrase != term {
			continue
		}
		words, found := 0, 0
		for _, word := range strings.Fields(term) {
			if len(word) >= 4 {
				words++
				if strings.Contains(title, word) {
					found++
				}
			}
		}
		if words > 0 && found == words {
			return true
		}
	}
	return false
}
