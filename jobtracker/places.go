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
	"charlotte": "NC", "chicago": "IL", "cincinnati": "OH", "cleveland": "OH", "dallas": "TX", "denver": "CO",
	"detroit": "MI", "foster city": "CA", "houston": "TX", "irvine": "CA", "las vegas": "NV",
	"los angeles": "CA", "menlo park": "CA", "miami": "FL", "milwaukee": "WI", "minneapolis": "MN",
	"mountain view": "CA", "nashville": "TN", "new york city": "NY", "nyc": "NY", "oakland": "CA",
	"palo alto": "CA", "philadelphia": "PA", "phoenix": "AZ", "pittsburgh": "PA", "raleigh": "NC",
	"redwood city": "CA", "sacramento": "CA", "salt lake city": "UT", "san diego": "CA",
	"san francisco": "CA", "san francisco bay area": "CA", "san jose": "CA", "san mateo": "CA",
	"santa clara": "CA", "seattle": "WA", "st louis": "MO", "sunnyvale": "CA", "tampa": "FL",
}

var (
	validStates = func() map[string]bool {
		valid := make(map[string]bool, len(stateCodes))
		for _, code := range stateCodes {
			valid[code] = true
		}
		return valid
	}()
	placeBreaks  = regexp.MustCompile(`\s*[;|/]\s*`)
	codePrefix   = regexp.MustCompile(`^US-([A-Z]{2})-`)
	segmentBreak = regexp.MustCompile(`\s*(?:,|:|\s[-–]\s)\s*`)
	inBrackets   = regexp.MustCompile(`\s*\([^)]*\)`)
	officeWords  = regexp.MustCompile(`(?i)^greater\s+|\s+(?:office|hq|area|metropolitan area|metro area)$`)
	trailingUSA  = regexp.MustCompile(`(?i)\s+(?:united states|usa)$`)
	payAmount    = regexp.MustCompile(`(?i)([0-9][0-9,]*(?:\.[0-9]+)?)\s?(k\b)?`)
	payByHour    = regexp.MustCompile(`(?i)(?:/|per)\s?h(?:ou)?r`)
)

// statesIn finds the US states a posting lists. Country codes look like state
// codes ("IN - Bangalore"), so a code counts only after a city or "US-".
func statesIn(job Job) []string {
	if job.International {
		return nil
	}
	found := make(map[string]bool)
	for _, place := range placeBreaks.Split(strings.ReplaceAll(job.Location, "D.C.", "DC"), -1) {
		place = codePrefix.ReplaceAllString(inBrackets.ReplaceAllString(place, ""), "US, $1, ")
		state := ""
		segments := segmentBreak.Split(trailingUSA.ReplaceAllString(strings.TrimSpace(place), ""), -1)
		for i, segment := range segments {
			if i > 0 && validStates[segment] {
				state = segment
			} else if code := stateCodes[strings.ToLower(segment)]; code != "" {
				state = code // The last one wins: "Washington, District of Columbia".
			}
		}
		for i := 0; state == "" && i < len(segments); i++ {
			state = cityStates[strings.ToLower(officeWords.ReplaceAllString(segments[i], ""))]
		}
		if state != "" {
			found[state] = true
		}
	}
	states := make([]string, 0, len(found))
	for state := range found {
		states = append(states, state)
	}
	sort.Strings(states)
	return states
}

// yearlyPay reads the lowest and highest posted pay. Hourly pay becomes a year
// of full-time hours. Amounts stay in the posting's own currency.
func yearlyPay(text string) (low, high float64) {
	if !strings.ContainsAny(text, "$£€") {
		return 0, 0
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
		if payByHour.MatchString(text) {
			amount *= 2080
		}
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
