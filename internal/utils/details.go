package utils

import (
	"html"
	"regexp"
	"strconv"
	"strings"

	"github.com/fr4nk3nst1ner/salarysleuth/internal/models"
)

const (
	maxNeeds      = 3
	maxNeedLength = 130
)

var (
	blockTags  = regexp.MustCompile(`(?i)<(?:/?(?:p|div|li|ul|ol|h[1-6]|tr|section)\b[^>]*|br\s*/?)>`)
	bulletTag  = regexp.MustCompile(`(?i)<li\b[^>]*>`)
	otherTags  = regexp.MustCompile(`<[^>]*>`)
	bulletMark = regexp.MustCompile(`^[\s\-–—•●▪◦*·]+`)
	sentences  = regexp.MustCompile(`[.!?;]\s+`)
	answered   = regexp.MustCompile(`(?i)([^.?!]*)\?\s+(no|yes)\b(\s*(?:/|or)\s*(?:no|yes)\b)?`)
	askedOfYou = regexp.MustCompile(`(?i)\byou\b`) // "Eligible for sponsorship? No."
	dottedUS   = regexp.MustCompile(`\bU\.\s?S\.(?:A\.)?`)

	needsHeading   = regexp.MustCompile(`(?i)\b(?:requirements?|qualifications?|must[- ]haves?|you(?:'ll| will)? (?:have|need|bring|are)|who you are|what we require|we(?:'re| are) looking for|(?:might|may|will|'ll) (?:thrive|be a (?:good|great) fit)|skills|about you|what you need|your (?:background|experience)|experience)\b`)
	extraHeading   = regexp.MustCompile(`(?i)\b(?:preferred|nice[- ]to[- ]haves?|bonus|pluses|plus if|ideally|even better|stand out|above and beyond|additional|good to have)\b`)
	desiredHeading = regexp.MustCompile(`(?i)\bdesir(?:ed|able)\b`) // Optional only after a required list: some employers have no other.
	moreRequired   = regexp.MustCompile(`(?i)\badditional (?:\w+ )?requirements?\b`)

	yearsAsked = regexp.MustCompile(`(?i)\b(\d{1,2})\s*(?:\+|\(\+\)|or more|plus)?\s*(?:(?:-|–|—|to)\s*\d{1,2}\s*\+?\s*)?(?:years?|yrs?|YoE)\b`)
	yearWords  = regexp.MustCompile(`(?i)\b(one|two|three|four|five|six|seven|eight|nine|ten|twelve|fifteen)(?: \(\d{1,2}\))?(?:\s*(?:to|-|–)\s*(?:\w+)(?: \(\d{1,2}\))?)?(?: or more| plus|\s?\+)? years?\b`)
	// Ways to qualify by degree, one after another. The easiest counts.
	schooling  = regexp.MustCompile(`(?i)\bhigh school\b|\bGED\b`)
	otherwise  = regexp.MustCompile(`(?i)^\W*(?:alternatively|option (?:[2-9]|[b-d]|two|three))\b`)
	endsWithOr = regexp.MustCompile(`(?i)\bor\W*$`)
	aboutWork  = regexp.MustCompile(`(?i)\b(?:experience|background|working|professional|industry|hands-on|track record|expertise|YoE)\b|\b(?:years?|yrs?)['’]?\s+(?:of|in|as|with|building|leading|managing|developing|designing|supporting|software (?:development|engineering))\b`)
	thenDoing  = regexp.MustCompile(`(?i)^\W*(?:(?:at least|minimum(?: of)?|a minimum of) )?\d{1,2}\s*\+? ?(?:years?|yrs?) (?:using|focus(?:ing|ed)|implementing)\b`)
	notAsked   = regexp.MustCompile(`(?i)\b(?:(?:less|fewer) than|up to|runway|exercise window|founded|for (?:over|more than|the (?:past|last))|(?:past|last|next|first|every|over the) \d|our \d+|years? old|vest|anniversary|year contract|contract(?:: | (?:for|of|length|term|duration|period)\b)|we have over|years of (?:US )?residency|warranty|tuition|years? (?:ago|in a row|track record|of (?:age|service|innovation|history))|company|combined|collective|often bring|like you)`)
	// "5+ years at a software company" and "you have 3 years of combined …" do ask.
	atCompany   = regexp.MustCompile(`(?i)\b(?:at|for|in|within|or) (?:an?|the|another|other|\w+) [^.;]*?\bcompan(?:y|ies)\b|\b(?:security|software|SaaS|product|technology|tech) compan(?:y|ies)\b`)
	companyWord = regexp.MustCompile(`(?i)\bcompan(?:y|ies)\b`)
	youCombine  = regexp.MustCompile(`(?i)^(?:you(?:'ve| have)?|have) .*?\bcombined\b|^(?:(?:at least|minimum(?: of)?|a minimum of) )?\d{1,2}\s*\+? years? (?:of )?combined\b`)
	// Only the part in brackets, or the last part, is optional.
	optionalPart = regexp.MustCompile(`(?i)\s*\([^()]*\w+ (?:is |are )?(?:preferred|(?:a|an \w+) plus)\)`)
	optionalEnd  = regexp.MustCompile(`(?i), with [^,;()]* a plus\b`)
	allOptional  = regexp.MustCompile(`(?i)^\s*\((?:strongly|highly|very|much|this|is|are|but|not required|nice to have|\W)*\s*(?:preferred|a plus)\)$`)
	ourTeam      = regexp.MustCompile(`(?i)\b(?:(?:on|across|within|in) our|our (?:\w+ )?(?:team|leadership))\b`)
	bonusAside   = regexp.MustCompile(`(?i)\s*(?:[—–(]|\s-|,)\s*(?:with )?bonus\b.*$`)
	// How employers write about themselves, outside a list: "with over 20 years of experience".
	theirYears   = regexp.MustCompile(`(?i)\b(?:over|nearly|almost|more than|we have) (?:over |nearly |almost |more than )?\d+\s*\+? years?\b`)
	optionalWord = regexp.MustCompile(`(?i)\b(?:preferred|beneficial|a (?:\w+ )?plus|bonus|nice to have|not (?:necessary|required|needed|mandatory)|desired|desirable|ideally|advantage|advantageous|helpful|additional opportunit)`)

	optionalYears = regexp.MustCompile(`(?i)\b(?:preferred|a (?:\w+ )?plus|bonus|nice to have|not (?:necessary|required|needed|mandatory)|desired|desirable|ideally\D*\d)\b`)

	// Another way to qualify: "or 7+ years in lieu of a degree".
	orStart    = regexp.MustCompile(`(?i)^\W*or\b`)
	orYears    = regexp.MustCompile(`(?i)\bor\s+(?:(?:at least|a minimum of|minimum(?: of)?|an?|the)\s+)*(?:(?:\w+ )?(?:bachelor|master|ph\.?d|degree|diploma)[^;,]*?|with (?:an? )?)?\b\d{1,2}\s*\+?\s*(?:or more )?(?:years?|yrs?)\b`)
	orDegree   = regexp.MustCompile(`(?i)\bor (?:an? )?(?:\w+ )?(?:bachelor|master|ph\.?d|degree)`)
	degreeWord = regexp.MustCompile(`(?i)\b(?:bachelor|master|ph\.?d|degree|diploma|B\.?S\.?|B\.?A\.?|M\.?S\.?)\b|\b(?:bachelor|master)'?s\b`)
	degreeOr   = regexp.MustCompile(`(?i)\b(?:bachelor|master|ph\.?d|degree|diploma)\b.*\bor (?:at least |a minimum of |minimum )?$`)
	inLieu     = regexp.MustCompile(`(?i)\b(?:in lieu|instead) of\b|\bsubstitut`)

	clearanceWord   = regexp.MustCompile(`(?i)\bTS/?\s?SCI\b|\btop[- ]secret\b|\b(?:security|secret|government|DoD|DOE|Q|federal|SCI|TS|active|public trust|personnel)\s+(?:level\s+)?(?:security\s+)?clearances?\b|\bpolygraph\b`)
	mustClear       = regexp.MustCompile(`(?i)^(?:you )?must (?:have|hold|possess) .*\bclearance`) // Not a heading, though short.
	clearanceNeeded = regexp.MustCompile(`(?i)\b(?:active|activ|current|currently|must|requir\w*|hold|holds|possess\w*|minimum|in[- ]scope)\b`)
	clearanceLater  = regexp.MustCompile(`(?i)\b(?:obtain\w*|post-start|acquire|eligib\w*|willing\w*|ability|able|clearable|get|achieve|qualify|clearance investigation|clearance(?:, including [^,]*,)? will be required|work(?:ing)? towards?)\b`)

	// A labelled field, with the kind of clearance in another.
	clearedAtStart  = regexp.MustCompile(`(?i)^clearance (?:required|needed) (?:for|to|at|before) start(?:ing)?: ?yes\b`)
	clearanceChoice = regexp.MustCompile(`(?i)\beither (?:already )?(?:have|hold|possess)\b.*\bclearance\b.*\bor (?:be )?(?:able|willing|eligible)\b`)
	fromStart       = regexp.MustCompile(`(?i)\b(?:on day one|(?:prior to|before|at|upon|by) (?:your |the )?(?:start\w*|(?:time of )?hire|joining))\b`)
	clearanceTitle  = regexp.MustCompile(`(?i)^\W*(?:security|government|personnel) clearances?\W*$`)
	clearanceNote   = regexp.MustCompile(`(?i)\s*\([^()]*(?:citizenship may be required|not required to start)\)`)
	polygraphLater  = regexp.MustCompile(`(?i)(?:\band |\()?(?:the |be )?(?:ability|able|willing) to (?:obtain|take|pass|complete) (?:an? )?(?:(?:CI|FS|counterintelligence|full[- ]scope|lifestyle) )*poly(?:graph)?\b\)?`)
	clearanceHeld   = regexp.MustCompile(`(?i)\b(?:active|current|existing|possess\w*|holds?)\b`)
	orLater         = regexp.MustCompile(`(?i)(?:\bor|\band those|/)\s*(?:(?:an?|the|have|has|be|must|is|are|being|demonstrated|current|currently)\s+){0,3}(?:obtain|eligib\w*|willing\w*|ability|able|clearable|get|achieve|qualify|work(?:ing)? towards?)\b`)
	noClearance     = regexp.MustCompile(`(?i)\bclearance (?:is )?(?:required|needed)[^:.]*: ?(?:no|none|n/a)\b|\bno (?:\w+ ){0,3}clearances?\b|\b(?:not|n't) (?:currently )?(?:require|need)\b|\bwithout (?:an? )?(?:\w+ ){0,2}clearance`)
	clearanceAside  = regexp.MustCompile(`(?i)\b(?:polygraph protection|positions with an?|may (?:also |eventually )?(?:require|need|be required)|in the future|(?:candidates|people|talent|professionals|personnel) with|hiring|with an active clearance, candidates|may provide|will receive|differential|recruit\w*|candidates requiring|clearance requirements|equal opportunity|to confirm|required by their role|only some roles|though most do not|specific roles|clearance standards|our specialists hold|RACF|ACF2)\b`)
	stillNeeded     = regexp.MustCompile(`(?i)\b(?:must|required|non-negotiable)\b`)
	notNeeded       = regexp.MustCompile(`(?i)\bnot (?:be )?(?:strictly |necessarily )?(?:required|necessary)\b`)

	citizenWord = regexp.MustCompile(`(?i)\b(?:US|United States|American)\s+(?:citizen|person|national)(?:s|ship)?\b|\bcitizenship\b`)
	citizenMust = regexp.MustCompile(`(?i)\b(?:must|requires?|required|requirement|only|limited to|restricted to)\b`)
	otherPlace  = regexp.MustCompile(`(?i)\b(?:UK|EU|United Kingdom|Brit\w+|Irish|Ireland|European?|Australian?|Japan\w*|Canad\w+|German\w*|French|France|Israel\w*|Indian?|Singapore\w*|Korean?|Dutch|Netherlands|New Zealand|Polish|Poland|Taiwan\w*|NATO|Five Eyes)\b`)
	otherStatus = regexp.MustCompile(`(?i)\bUS persons?\b|United States persons?|permanent residen(?:t|cy)|green card|refugee|asyl|\bnationals?\b`)
	// The usual export-control wording ends by letting anyone else in who can be cleared for it.
	orAuthorized = regexp.MustCompile(`(?i)\bor,? (?:\([A-Z]\) )?(?:be )?eligible (?:and reasonably likely )?to obtain (?:the|any) (?:required|necessary) (?:export )?authori[sz]ations?\b`)
	notCitizens  = regexp.MustCompile(`(?i)\b(?:no (?:US )?citizenship|which may include|any citizenship|citizenship (?:report|verification)|country of citizenship|proof of (?:their |your )?(?:country of|US citizenship or)|relatives|citizenship (?:is )?required: no)\b`)
	nationalNot  = regexp.MustCompile(`(?i)\bnational (?:security|baseline|average|median|compensation)\b`)
	equalChance  = regexp.MustCompile(`(?i)\b(?:positions with an?|regardless|without regard|discriminat\w*|irrespective|equal opportunity|may (?:be required|require)|restrictions|some (?:roles|positions)|certain (?:roles|positions))\b`)

	sponsorWord  = regexp.MustCompile(`(?i)\bsponsor\w*\b`)
	visaWord     = regexp.MustCompile(`(?i)\b(?:visas?|H-?1B|immigration|work authori[sz]ation|authori[sz]ed to work|employment authori[sz]ation|work permits?)\b`)
	noSponsor    = regexp.MustCompile(`(?i)\b(?:not|unable|cannot|can't|won't|don't|doesn't|isn't|aren't|without|no|neither|never|ineligible)\b`)
	notRefusal   = regexp.MustCompile(`(?i)\bat no (?:\w+ )?(?:cost|charge|expense)\b|\b(?:not|n't) (?:yet |currently |already )?(?:authori[sz]ed|an? (?:US )?citizen|have (?:work )?authori[sz]ation)\b|\bno (?:problem|matter)\b`)
	doesSponsor  = regexp.MustCompile(`(?i)\b(?:we (?:do |can |will |are able to |also |are happy to |are open to )?(?:sponsor|offer|provide|support)|sponsorship (?:is |may be )?(?:available|offered|provided|possible|supported)|will sponsor|able to sponsor|open to sponsor\w*|(?:offers?|provides?) (?:\w+ )?(?:visa|immigration|H-?1B)|eligible for (?:visa|immigration|H-?1B)?\s*sponsorship)`)
	otherSponsor = regexp.MustCompile(`(?i)\bfor roles outside of\b|\bexport|executive sponsor|clearance|candidates (?:in |\(|[A-Z]\w+:)`)
)

type descriptionLine struct {
	text   string
	bullet bool // An item of a list, so not a heading.
}

// descriptionLines turns a job description, HTML or plain, into its lines.
func descriptionLines(description string) []descriptionLine {
	if strings.Contains(description, "&lt;") {
		description = html.UnescapeString(description)
	}
	description = bulletTag.ReplaceAllString(description, "\n• ")
	description = otherTags.ReplaceAllString(blockTags.ReplaceAllString(description, "\n"), "")
	description = strings.ReplaceAll(html.UnescapeString(description), "’", "'")
	var lines []descriptionLine
	bullet := false
	for _, line := range strings.Split(description, "\n") {
		text := bulletMark.ReplaceAllString(line, "")
		// The mark can stand alone, before a paragraph inside the item.
		bullet = bullet || strings.TrimSpace(strings.TrimSuffix(line, text)) != ""
		if text = strings.Join(strings.Fields(text), " "); text != "" {
			lines = append(lines, descriptionLine{dottedUS.ReplaceAllString(text, "US"), bullet})
			bullet = false
		}
	}
	return lines
}

// ReadDetails finds what a job asks for. It says nothing where the wording is
// unclear, because a wrong answer would hide a job or waste someone's time.
func ReadDetails(description string) *models.JobDetails {
	var details models.JobDetails
	asked, extra := false, false // The part of the description being read.
	listed := false              // A required list came before.
	sponsors, refuses := false, false
	eitherWay := false             // "Have a clearance, or be able to get one."
	yearsBefore, yearsLast := 0, 0 // Without the last sentence, and in it.
	byDegree, or := false, false   // What the last sentence was.
	lines := descriptionLines(description)
	details.Text = keepDescription(lines)
	skills, about := newSkillReader(), false // about is a part on something else, such as benefits.
	for _, item := range lines {
		line, colon := item.text, strings.HasSuffix(item.text, ":") || strings.HasSuffix(item.text, "...")
		if len(line) < 90 && (!item.bullet || colon) && !yearsAsked.MatchString(inDigits(line)) && !mustClear.MatchString(line) && (colon || !strings.HasSuffix(line, ".")) {
			short := len(strings.Fields(line))
			if !item.bullet && (colon || short < 9) {
				about = otherHeading.MatchString(line)
			}
			if (extraHeading.MatchString(line) || listed && desiredHeading.MatchString(line)) && !moreRequired.MatchString(line) && (colon || short < 6) {
				asked, extra = false, true
				skills.heading()
				continue
			}
			if !item.bullet && needsHeading.MatchString(line) && !strings.Contains(strings.ToLower(line), "impact") && (colon || short < 9) {
				asked, extra, listed = true, false, true
				skills.heading()
				continue
			}
			if !item.bullet && colon {
				asked, extra = false, false
				skills.heading()
				continue
			}
		}
		skills.read(item, asked && !about, extra && !about)
		if asked && len(details.Needs) < maxNeeds && len(line) >= 25 && len(line) < 600 && !strings.HasPrefix(line, "We ") && !strings.HasPrefix(line, "We're ") {
			details.Needs = append(details.Needs, shorten(line))
		}
		for _, sentence := range sentences.Split(withAnswers(line), -1) {
			if !extra {
				years := 0
				if item.bullet || asked || !theirYears.MatchString(sentence) {
					years = yearsIn(sentence)
				}
				degree := years > 0 && (degreeWord.MatchString(sentence) || schooling.MatchString(sentence))
				another := or || degree && byDegree || orStart.MatchString(sentence) || otherwise.MatchString(sentence)
				byDegree, or = degree, endsWithOr.MatchString(sentence)
				if !another {
					yearsBefore, yearsLast = max(yearsBefore, yearsLast), years // Every requirement counts.
				} else if years > 0 && years < yearsLast {
					yearsLast = years // The easier of two ways to qualify.
				}
			}
			eitherWay = eitherWay || clearanceChoice.MatchString(sentence)
			details.Clearance = strongest(details.Clearance, clearanceIn(sentence, asked, extra))
			citizen := citizenIn(sentence, extra)
			if citizen == "person" && orAuthorized.MatchString(line) { // Often split from it by "8 U.S.C. §".
				citizen = "export"
			}
			details.Citizen = strongest(details.Citizen, citizen)
			switch visaIn(sentence) {
			case "yes":
				sponsors = true
			case "no":
				refuses = true
			}
		}
	}
	if eitherWay && details.Clearance == "active" {
		details.Clearance = "obtain"
	}
	details.Skills = skills.skills()
	details.Years = max(yearsBefore, yearsLast)
	// "We do sponsor visas, but can't for every role" is still a yes.
	if sponsors {
		details.Visa = "yes"
	} else if refuses {
		details.Visa = "no"
	}
	if details.Empty() {
		return nil
	}
	return &details
}

func shorten(line string) string {
	if len(line) <= maxNeedLength {
		return strings.TrimRight(line, " ;,")
	}
	cut := strings.LastIndex(line[:maxNeedLength], " ")
	if cut < 0 {
		cut = 0
	}
	return strings.TrimRight(line[:cut], " ,;:.-–(") + "…"
}

// yearsIn is the least experience a sentence accepts, or 0 if it asks for none.
func yearsIn(sentence string) int {
	sentence = bonusAside.ReplaceAllString(optionalEnd.ReplaceAllString(withoutOptional(inDigits(sentence)), ""), "")
	found := yearsAsked.FindAllStringSubmatchIndex(sentence, -1)
	if found == nil || !aboutWork.MatchString(sentence) && !thenDoing.MatchString(sentence) || notAsked.MatchString(claimsOf(sentence)) || optionalYears.MatchString(sentence) {
		return 0
	}
	least := 0
	either := orYears.MatchString(sentence)
	if !either && inLieu.MatchString(sentence) {
		return 0
	}
	for _, match := range found {
		years, _ := strconv.Atoi(sentence[match[2]:match[3]])
		if years > 0 && years <= 25 && (least == 0 || years < least) {
			least = years
		}
		if !either {
			break // "8+ years, with 3+ years leading" asks for eight.
		}
	}
	// A degree can be enough by itself, before or after the "or".
	before, after := sentence[:found[0][0]], sentence[found[0][1]:]
	if degreeOr.MatchString(before) {
		return 0
	}
	if or := orDegree.FindStringIndex(after); or != nil && !degreeWord.MatchString(after[:or[0]]) && !yearsAsked.MatchString(after[or[0]:]) {
		return 0
	}
	return least
}

var numberWords = map[string]string{"one": "1", "two": "2", "three": "3", "four": "4", "five": "5", "six": "6", "seven": "7", "eight": "8", "nine": "9", "ten": "10", "twelve": "12", "fifteen": "15"}

// inDigits turns "eight years" and "five (5) years" into figures.
func inDigits(sentence string) string {
	return yearWords.ReplaceAllStringFunc(sentence, func(match string) string {
		return numberWords[strings.ToLower(yearWords.FindStringSubmatch(match)[1])] + "+ years"
	})
}

// claimsOf drops the words that only seem to be about the employer.
func claimsOf(sentence string) string {
	if youCombine.MatchString(sentence) && !ourTeam.MatchString(sentence) {
		sentence = strings.Replace(sentence, "combined", "", 1)
	}
	return atCompany.ReplaceAllStringFunc(sentence, func(match string) string { return companyWord.ReplaceAllString(match, "firm") })
}

// withAnswers joins a question to its answer, unless the applicant is being asked.
func withAnswers(line string) string {
	return answered.ReplaceAllStringFunc(line, func(match string) string {
		parts := answered.FindStringSubmatch(match)
		if parts[3] != "" || askedOfYou.MatchString(parts[1]) {
			return match
		}
		return parts[1] + ": " + parts[2]
	})
}

// withoutOptional drops "(Top Secret preferred)" but keeps "(preferred)", which is about the whole sentence.
func withoutOptional(sentence string) string {
	return optionalPart.ReplaceAllStringFunc(sentence, func(match string) string {
		if allOptional.MatchString(match) {
			return match
		}
		return ""
	})
}

func clearanceIn(sentence string, asked, extra bool) string {
	if clearedAtStart.MatchString(sentence) {
		return "active"
	}
	if firm := withoutOptional(sentence); !clearanceTitle.MatchString(firm) {
		sentence = firm
	}
	sentence = clearanceNote.ReplaceAllString(sentence, "")
	if later := polygraphLater.FindStringIndex(sentence); later != nil && clearanceWord.MatchString(sentence[:later[0]]) {
		sentence = sentence[:later[0]] + sentence[later[1]:] // A polygraph can follow a clearance held already.
	}
	if fromStart.MatchString(sentence) {
		sentence = strings.Replace(sentence, "will be required", "is required", 1)
	}
	if clearanceTitle.MatchString(sentence) || !clearanceWord.MatchString(sentence) || clearanceAside.MatchString(sentence) || noClearance.MatchString(notNeeded.ReplaceAllString(sentence, "")) {
		return ""
	}
	if (extra || optionalWord.MatchString(sentence)) && !stillNeeded.MatchString(notNeeded.ReplaceAllString(sentence, "")) {
		return "helpful"
	}
	if later := clearanceLater.FindStringIndex(sentence); later != nil {
		// "Active Secret, and willing to get Top Secret" needs one already.
		if clearanceHeld.MatchString(sentence[:later[0]]) && !orLater.MatchString(sentence) {
			return "active"
		}
		return "obtain"
	}
	if clearanceNeeded.MatchString(sentence) || (asked && len(sentence) < 80) {
		return "active"
	}
	return ""
}

func strongest(a, b string) string {
	rank := map[string]int{"": 0, "helpful": 1, "obtain": 2, "active": 3, "export": 1, "person": 2, "citizen": 3}
	if rank[b] > rank[a] {
		return b
	}
	return a
}

func citizenIn(sentence string, extra bool) string {
	sentence = nationalNot.ReplaceAllString(sentence, "") // "US national security agencies"
	if notCitizens.MatchString(sentence) {
		return ""
	}
	if extra && !stillNeeded.MatchString(notNeeded.ReplaceAllString(sentence, "")) || !citizenWord.MatchString(sentence) || otherPlace.MatchString(sentence) || equalChance.MatchString(sentence) || optionalWord.MatchString(sentence) {
		return ""
	}
	if !citizenMust.MatchString(sentence) && len(sentence) > 60 { // "US Citizen (no dual citizenship)" stands alone.
		return ""
	}
	if otherStatus.MatchString(sentence) {
		return "person"
	}
	return "citizen"
}

func visaIn(sentence string) string {
	if !sponsorWord.MatchString(sentence) || !visaWord.MatchString(sentence) || otherSponsor.MatchString(sentence) {
		return ""
	}
	if noSponsor.MatchString(notRefusal.ReplaceAllString(sentence, "")) {
		return "no"
	}
	if doesSponsor.MatchString(sentence) {
		return "yes"
	}
	return ""
}
