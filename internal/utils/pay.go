package utils

import (
	"fmt"
	"html"
	"regexp"
	"strconv"
	"strings"
)

const payAmount = `([$£€])\s?(\d{1,3}(?:,\d{3})+|\d+)(\.\d+)?\s?([kK]\b)?`

var (
	payTags   = regexp.MustCompile(`<[^>]*>`)
	paySpaces = regexp.MustCompile(`\s+`)
	payUnit   = `(?:\s?(?:USD|GBP|EUR))?(?:\s?(?:/|per |an? )\s?(?:yr|year|annum|hr|hour))?`
	payRange  = regexp.MustCompile(payAmount + payUnit + `\s?(?:-|–|—|to|and)\s?(?:USD\s?)?` + `([$£€]?)\s?(\d{1,3}(?:,\d{3})+|\d+)(\.\d+)?\s?([kK]\b)?`)
	paySingle = regexp.MustCompile(payAmount)
	payHourly = regexp.MustCompile(`(?i)^\s?(?:USD\s?)?(?:/|per |an? )?\s?(?:hr|hour)|^\s?hourly`)
	payYearly = regexp.MustCompile(`(?i)^\s?(?:USD\s?)?(?:(?:/|per |an? )\s?(?:yr|year|annum)|annual)`)
	payWords  = regexp.MustCompile(`(?i)salary|compensation|base pay|pay range|pay rate|hourly rate|wage`)
)

// FindSalaryInText returns the first posted pay in plain or HTML text, such as
// "$320,000 - $405,000" or "$65 - $125/hr", or "" if there is none. Amounts that
// aren't pay, such as funding or a bonus, are left out.
func FindSalaryInText(text string) string {
	// Greenhouse sends HTML that is itself escaped.
	text = html.UnescapeString(html.UnescapeString(text))
	text = paySpaces.ReplaceAllString(payTags.ReplaceAllString(text, " "), " ")

	for _, m := range payRange.FindAllStringSubmatchIndex(text, -1) {
		part := func(i int) string {
			if m[2*i] < 0 {
				return ""
			}
			return text[m[2*i]:m[2*i+1]]
		}
		lowK, highK := part(4) != "", part(8) != ""
		low, high := payNumber(part(2), part(3), lowK || highK && len(part(2)) <= 3), payNumber(part(6), part(7), highK || lowK && len(part(6)) <= 3)
		hourly := payHourly.MatchString(text[m[1]:]) || strings.Contains(strings.ToLower(text[m[0]:m[1]]), "/hr") || strings.Contains(strings.ToLower(text[m[0]:m[1]]), "hour")
		if low <= high && payLikely(low, hourly) && payLikely(high, hourly) && !payOtherAmount(text, m[1]) {
			if low == high {
				return payText(part(1), low, hourly) + payPer(hourly)
			}
			return payText(part(1), low, hourly) + " - " + payText(part(1), high, hourly) + payPer(hourly)
		}
	}
	for _, m := range paySingle.FindAllStringSubmatchIndex(text, -1) {
		rest := text[m[1]:]
		hourly := payHourly.MatchString(rest)
		start := m[0] - 60
		if start < 0 {
			start = 0
		}
		if !hourly && !payYearly.MatchString(rest) && !payWords.MatchString(text[start:m[0]]) {
			continue
		}
		cents := ""
		if m[6] >= 0 {
			cents = text[m[6]:m[7]]
		}
		amount := payNumber(text[m[4]:m[5]], cents, m[8] >= 0)
		if payLikely(amount, hourly) && !payOtherAmount(text, m[1]) {
			return payText(text[m[2]:m[3]], amount, hourly) + payPer(hourly)
		}
	}
	return ""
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

// payOtherAmount spots "$50,000 sign-on bonus" and "$66 - $70 million".
func payOtherAmount(text string, end int) bool {
	rest := strings.ToLower(strings.TrimSpace(text[end:]))
	for _, word := range []string{"million", "billion", "bonus", "sign-on", "signing", "m ", "b ", "in equity", "in funding", "/month", "per month"} {
		if strings.HasPrefix(rest, word) {
			return true
		}
	}
	return false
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
