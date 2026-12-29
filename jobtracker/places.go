package main

import (
	"regexp"
	"sort"
	"strconv"
	"strings"
)

// stateCodes are the names and codes people use for US states.
var stateCodes = map[string]string{
	"alabama": "AL", "alaska": "AK", "arizona": "AZ", "arkansas": "AR", "california": "CA", "colorado": "CO",
	"connecticut": "CT", "delaware": "DE", "district of columbia": "DC", "florida": "FL", "georgia": "GA",
	"hawaii": "HI", "idaho": "ID", "illinois": "IL", "indiana": "IN", "iowa": "IA", "kansas": "KS",
	"kentucky": "KY", "louisiana": "LA", "maine": "ME", "maryland": "MD", "massachusetts": "MA",
	"michigan": "MI", "minnesota": "MN", "mississippi": "MS", "missouri": "MO", "montana": "MT",
	"nebraska": "NE", "nevada": "NV", "new hampshire": "NH", "new jersey": "NJ", "new mexico": "NM",
	"new york": "NY", "north carolina": "NC", "north dakota": "ND", "ohio": "OH", "oklahoma": "OK",
	"oregon": "OR", "pennsylvania": "PA", "rhode island": "RI", "south carolina": "SC", "south dakota": "SD",
	"tennessee": "TN", "texas": "TX", "utah": "UT", "vermont": "VT", "virginia": "VA", "washington": "WA",
	"west virginia": "WV", "wisconsin": "WI", "wyoming": "WY",
}

// cityStates covers cities that job sites often list without a state.
var cityStates = map[string]string{
	"atlanta": "GA", "austin": "TX", "baltimore": "MD", "bellevue": "WA", "boston": "MA", "boulder": "CO",
	"charlotte": "NC", "chicago": "IL", "cincinnati": "OH", "cleveland": "OH", "dallas": "TX", "dallas-fort worth": "TX", "denver": "CO",
	"detroit": "MI", "foster city": "CA", "hartford": "CT", "houston": "TX", "indianapolis": "IN", "irvine": "CA", "las vegas": "NV",
	"los angeles": "CA", "menlo park": "CA", "miami": "FL", "miami-fort lauderdale": "FL", "milwaukee": "WI", "minneapolis": "MN",
	"mountain view": "CA", "nashville": "TN", "new york city": "NY", "nyc": "NY", "oakland": "CA", "orlando": "FL",
	"palo alto": "CA", "philadelphia": "PA", "phoenix": "AZ", "pittsburgh": "PA", "raleigh": "NC",
	"redwood city": "CA", "sacramento": "CA", "salt lake city": "UT", "san diego": "CA",
	"san francisco": "CA", "san francisco bay area": "CA", "san jose": "CA", "san mateo": "CA",
	"santa clara": "CA", "seattle": "WA", "sf": "CA", "st louis": "MO", "sunnyvale": "CA", "tampa": "FL", "tampa bay": "FL", "washington dc": "DC", "washington dc-baltimore": "DC",
}

var (
	validStates = func() map[string]bool {
		valid := make(map[string]bool, len(stateCodes))
		for _, code := range stateCodes {
			valid[code] = true
		}
		return valid
	}()
	placeBreaks  = regexp.MustCompile(`\s*[;|/&()]\s*|\s+(?:or|and)\s+`)
	codePrefix   = regexp.MustCompile(`^US-([A-Z]{2})-`)
	segmentBreak = regexp.MustCompile(`\s*(?:,|:|\s[-–]\s)\s*`)
	officeWords  = regexp.MustCompile(`(?i)^greater\s+|\s+(?:office|hq|area|metroplex|metropolitan area|metro area|metro)$`)
	trailingUSA  = regexp.MustCompile(`(?i)\s+(?:united states|usa)$`)
	payMoney     = regexp.MustCompile(`[$£€]|\b(?:USD|EUR|GBP|CAD|AUD|CHF|SGD)\b`)
	payAmount    = regexp.MustCompile(`(?i)([0-9][0-9,]*(?:\.[0-9]+)?)\s?(k\b)?`)
	payPeriods   = []struct {
		pattern *regexp.Regexp
		perYear float64
	}{
		{regexp.MustCompile(`(?i)(?:/|per)[\s-]?h(?:ou)?r`), 2080}, // Full-time hours.
		{regexp.MustCompile(`(?i)(?:/|per)[\s-]?day`), 260},
		{regexp.MustCompile(`(?i)(?:/|per)[\s-]?w(?:ee)?k`), 52},
		{regexp.MustCompile(`(?i)(?:/|per)[\s-]?mo(?:nth)?`), 12},
	}
)

// statesIn finds the US states a posting lists. Country codes look like state
// codes ("IN - Bangalore"), so a code counts only after a city or "US-".
func statesIn(job Job) []string {
	if job.International {
		return nil
	}
	found := make(map[string]bool)
	for _, place := range placeBreaks.Split(strings.ReplaceAll(job.Location, "D.C.", "DC"), -1) {
		place = codePrefix.ReplaceAllString(place, "US, $1, ")
		segments := segmentBreak.Split(trailingUSA.ReplaceAllString(strings.TrimSpace(place), ""), -1)
		state := func(i int) string {
			if i > 0 && i < len(segments) && validStates[segments[i]] {
				return segments[i]
			}
			if i < len(segments) {
				return stateCodes[strings.ToLower(officeWords.ReplaceAllString(segments[i], ""))]
			}
			return ""
		}
		for i, segment := range segments {
			code := state(i)
			if (code == "" || !validStates[segment]) && state(i+1) != "" {
				// A city before its state: "New York, NY", "Washington, DC". New York
				// may instead be the next city: "San Francisco, New York".
				if city := cityStates[strings.ToLower(segment)]; city != "" && strings.EqualFold(segments[i+1], "new york") {
					found[city] = true
				}
				continue
			}
			if code == "" {
				code = cityStates[strings.ToLower(officeWords.ReplaceAllString(segment, ""))]
			}
			if code != "" {
				found[code] = true
			}
		}
	}
	states := make([]string, 0, len(found))
	for state := range found {
		states = append(states, state)
	}
	sort.Strings(states)
	return states
}

// yearlyPay reads the lowest and highest posted pay. Other pay becomes a
// full-time year. Amounts stay in the posting's own currency.
func yearlyPay(text string) (low, high float64) {
	if !payMoney.MatchString(text) {
		return 0, 0
	}
	perYear := 1.0
	for _, period := range payPeriods {
		if period.pattern.MatchString(text) {
			perYear = period.perYear
			break
		}
	}
	matches := payAmount.FindAllStringSubmatch(text, -1)
	for i, match := range matches {
		amount, err := strconv.ParseFloat(strings.ReplaceAll(match[1], ",", ""), 64)
		if err != nil {
			continue
		}
		// "$150 - $200K" means thousands for both.
		if match[2] != "" || (i+1 < len(matches) && matches[i+1][2] != "" && amount < 1000) {
			amount *= 1000
		}
		amount *= perYear
		if low == 0 || amount < low {
			low = amount
		}
		if amount > high {
			high = amount
		}
	}
	return low, high
}

// readFacts works out what the pay and place filters compare.
func (t *TaggedJob) readFacts() {
	t.Tags.States = statesIn(t.Job)
	t.Tags.PayLow, t.Tags.PayHigh = yearlyPay(t.Job.SalaryRange)
}
