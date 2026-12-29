package utils

import (
	"fmt"
	"html"
	"regexp"
	"strconv"
	"strings"
)

const (
	payAmount = `((?:US|CA|AU|C|A)?[$£€])\s?(\d{1,3}(?:,\d{3})+|\d+)(\.\d+)?\s?([kK]\b)?`
	payBare   = `(\d{2,3},\d{3}(?:\.\d{2})?)`
	payPeriod = `(?:\s?(?:USD|CAD|AUD|GBP|EUR))?(?:\s?(?:/|per |an? )\s?(?:yr|year|annum|hr|hour))?`
)

var (
	payTags   = regexp.MustCompile(`<[^>]*>`)
	paySpaces = regexp.MustCompile(`\s+`)
	payRange  = regexp.MustCompile(payAmount + payPeriod + `\s?(?:-|–|—|to|and)\s?(?:USD\s?)?(?:(?:US|CA|AU|C|A)?[$£€])?\s?(\d{1,3}(?:,\d{3})+|\d+)(\.\d+)?\s?([kK]\b)?`)
	paySingle = regexp.MustCompile(payAmount)
	payHourly = regexp.MustCompile(`(?i)^\s?(?:USD\s?)?(?:/|per |an? )?\s?(?:hr|hour)|^\s?hourly`)
	payYearly = regexp.MustCompile(`(?i)^\s?(?:USD\s?)?(?:(?:/|per |an? )\s?(?:yr|year|annum)|annual)`)
	payWords  = regexp.MustCompile(`(?i)salary|compensation|\bpay\b|base|hourly rate|wage|\bOTE\b|hiring range`)
	// Amounts described this way before or after the number are something else.
	payOtherBefore = regexp.MustCompile(`(?i)bount|payout|budget|tuition|referral|reimburs|stipend|sign-?on|signing|raised|funding|revenue|valuation|equity|grants?\b|insurance|contracts?\b|401|bonus(?:es)? (?:of|up to|from)`)
	payOtherAfter  = regexp.MustCompile(`(?i)^\s?(?:USD\s?)?(?:(?:ISK|MXN|SGD|HKD|NZD|TWD|NTD|BRL|ARS|CLP|COP)\b|million|billion|[mb]\b|/\s?month|per month|a month|(?:sign-?on|signing|referral|annual|retention)?\s?bonus(?:es)?\s?(?:[.,;]|$|for|upon)|sign-?on|signing|referral|in (?:equity|funding|revenue|tuition)|stipend|budget|tuition)`)
	// "157,000 - 216,000 USD", "122,200.00 - 152,750.00 - 183,300.00 USD".
	payCodeAfter  = regexp.MustCompile(`(^|[^\d$£€.,])` + payBare + `\s?[-–—]\s?(?:` + payBare + `\s?[-–—]\s?)?` + payBare + `\s?USD\b`)
	payCodeBefore = regexp.MustCompile(`\bUSD\s?` + payBare + `\s?(?:[-–—]|to)\s?(?:USD\s?)?` + payBare)
	payHourlyWord = regexp.MustCompile(`(?i)\bhourly\b|\bper hour\b`)
	payCurrency   = regexp.MustCompile(`^\s?(CAD|AUD)\b`)
)

// FindSalaryInText returns the posted pay in plain or HTML text, such as
// "$320,000 - $405,000" or "$65 - $125/hr", or "" if there is none. A range
// introduced as pay wins over one that isn't, and amounts such as a budget,
// a bounty or a bonus are left out.
func FindSalaryInText(text string) string {
	// Greenhouse sends HTML that is itself escaped.
	text = html.UnescapeString(html.UnescapeString(text))
	text = paySpaces.ReplaceAllString(payTags.ReplaceAllString(text, " "), " ")

	text = payCodeAfter.ReplaceAllString(text, "$1$$$2 - $$$4 USD")
	text = payCodeBefore.ReplaceAllString(text, "$$$1 - $$$2 USD")

	unlabeled := ""
	for _, m := range payRange.FindAllStringSubmatchIndex(text, -1) {
		part := func(i int) string {
			if m[2*i] < 0 {
				return ""
			}
			return text[m[2*i]:m[2*i+1]]
		}
		lowK, highK := part(4) != "", part(7) != ""
		low := payNumber(part(2), part(3), lowK || highK && len(part(2)) <= 3)
		high := payNumber(part(5), part(6), highK || lowK && len(part(5)) <= 3)
		whole, rest := strings.ToLower(text[m[0]:m[1]]), text[m[1]:]
		hourly := payHourly.MatchString(rest) || strings.Contains(whole, "hr") || strings.Contains(whole, "hour")
		before := payBefore(text, m[0])
		hourly = hourly || high <= 1000 && payHourlyWord.MatchString(before)
		if low > high || !payLikely(low, hourly) || !payLikely(high, hourly) || payOtherAfter.MatchString(rest) || payForOther(before) {
			continue
		}
		symbol := paySymbol(part(1), rest)
		pay := payText(symbol, low, hourly)
		if low != high {
			pay += " - " + payText(symbol, high, hourly)
		}
		pay += payPer(hourly)
		if payWords.MatchString(before) {
			return pay
		}
		if unlabeled == "" {
			unlabeled = pay
		}
	}
	if unlabeled != "" {
		return unlabeled
	}
	for _, m := range paySingle.FindAllStringSubmatchIndex(text, -1) {
		rest, before := text[m[1]:], payBefore(text, m[0])
		hourly := payHourly.MatchString(rest) || m[8] < 0 && m[5]-m[4] <= 3 && payHourlyWord.MatchString(before)
		if !hourly && !payYearly.MatchString(rest) && !payWords.MatchString(before) {
			continue
		}
		cents := ""
		if m[6] >= 0 {
			cents = text[m[6]:m[7]]
		}
		amount := payNumber(text[m[4]:m[5]], cents, m[8] >= 0)
		if payLikely(amount, hourly) && !payOtherAfter.MatchString(rest) && !payForOther(before) {
			return payText(paySymbol(text[m[2]:m[3]], rest), amount, hourly) + payPer(hourly)
		}
	}
	return ""
}

// payBefore is the part of the sentence that leads up to an amount.
func payBefore(text string, end int) string {
	start := end - 90
	if start < 0 {
		start = 0
	}
	before := text[start:end]
	for _, stop := range []string{". ", "! ", "; ", "… "} {
		if i := strings.LastIndex(before, stop); i >= 0 {
			before = before[i+len(stop):]
		}
	}
	return before
}

// payForOther reports whether the words nearest an amount describe something
// other than pay, as in "salary plus a signing bonus of".
func payForOther(before string) bool {
	last := func(words *regexp.Regexp) int {
		if all := words.FindAllStringIndex(before, -1); len(all) > 0 {
			return all[len(all)-1][0]
		}
		return -1
	}
	return last(payOtherBefore) > last(payWords)
}

func paySymbol(symbol, rest string) string {
	switch symbol {
	case "US$":
		return "$"
	case "C$":
		return "CA$"
	case "AU$":
		return "A$"
	case "$":
		if code := payCurrency.FindStringSubmatch(rest); code != nil {
			return map[string]string{"CAD": "CA$", "AUD": "A$"}[code[1]]
		}
	}
	return symbol
}

func payNumber(whole, cents string, thousands bool) float64 {
	n, _ := strconv.ParseFloat(strings.ReplaceAll(whole, ",", "")+cents, 64)
	if thousands {
		n *= 1000
	}
	return n
}

func payLikely(amount float64, hourly bool) bool {
	if hourly {
		return amount >= 7 && amount <= 1000
	}
	return amount >= 15000 && amount <= 3000000
}

func payText(symbol string, amount float64, hourly bool) string {
	if hourly && amount != float64(int(amount)) {
		return fmt.Sprintf("%s%.2f", symbol, amount)
	}
	digits := strconv.Itoa(int(amount + 0.5))
	for i := len(digits) - 3; i > 0; i -= 3 {
		digits = digits[:i] + "," + digits[i:]
	}
	return symbol + digits
}

func payPer(hourly bool) string {
	if hourly {
		return "/hr"
	}
	return ""
}
