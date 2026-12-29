package utils

import (
	"regexp"
	"strings"
)

var (
	usPlace = regexp.MustCompile(`(?i)\b(united states|usa|u\.s\.a?|alabama|alaska|arizona|arkansas|california|colorado|connecticut|delaware|florida|hawaii|idaho|illinois|indiana|iowa|kansas|kentucky|louisiana|maine|maryland|massachusetts|michigan|minnesota|mississippi|missouri|montana|nebraska|nevada|new hampshire|new jersey|new mexico|new york|north carolina|north dakota|ohio|oklahoma|oregon|pennsylvania|rhode island|south carolina|south dakota|tennessee|texas|utah|vermont|virginia|washington|west virginia|wisconsin|wyoming|district of columbia|san francisco|seattle|chicago|boston|austin|atlanta|denver|los angeles|bay area)\b`)
	// Codes that are also used for other countries (IN, DE, CA, IL...) are weaker.
	usCode     = regexp.MustCompile(`\b(US|AL|AK|AZ|CT|DC|FL|HI|IA|ID|KS|KY|MD|MI|MN|MO|MS|NC|ND|NH|NJ|NM|NV|NY|OH|OK|OR|RI|SC|TN|TX|UT|VA|VT|WA|WI|WV|WY)\b`)
	usWeakCode = regexp.MustCompile(`,\s*(CA|CO|DE|GA|IL|IN|LA|MA|ME|MT|NE|PA|SD|AR)\b`)
	foreign    = regexp.MustCompile(`(?i)\b(canada|ontario|quebec|québec|british columbia|alberta|manitoba|nova scotia|toronto|vancouver|montreal|montréal|ottawa|calgary|mexico|brazil|brasil|argentina|buenos aires|chile|colombia|bogot[aá]|peru|costa rica|uruguay|united kingdom|uk|england|scotland|wales|northern ireland|london|manchester|edinburgh|belfast|ireland|dublin|france|paris|germany|deutschland|berlin|munich|münchen|hamburg|frankfurt|netherlands|amsterdam|belgium|brussels|luxembourg|switzerland|zurich|zürich|geneva|austria|vienna|italy|milan|rome|spain|madrid|barcelona|portugal|lisbon|poland|warsaw|krakow|kraków|czechia|czech republic|prague|slovakia|hungary|budapest|romania|bucharest|bulgaria|sofia|greece|athens|serbia|belgrade|croatia|slovenia|ukraine|kyiv|estonia|tallinn|latvia|lithuania|vilnius|sweden|stockholm|norway|oslo|denmark|copenhagen|finland|helsinki|iceland|turkey|türkiye|istanbul|israel|tel aviv|jordan|lebanon|egypt|cairo|morocco|nigeria|lagos|kenya|nairobi|ghana|south africa|cape town|johannesburg|united arab emirates|uae|dubai|abu dhabi|saudi arabia|riyadh|qatar|doha|kuwait|bahrain|oman|india|bengaluru|bangalore|pune|hyderabad|mumbai|delhi|gurgaon|gurugram|noida|chennai|pakistan|karachi|lahore|bangladesh|sri lanka|nepal|china|beijing|shanghai|shenzhen|hong kong|taiwan|taipei|japan|tokyo|osaka|south korea|korea|seoul|singapore|malaysia|kuala lumpur|thailand|bangkok|vietnam|hanoi|ho chi minh|philippines|manila|indonesia|jakarta|australia|sydney|melbourne|brisbane|perth|canberra|new zealand|auckland|wellington|emea|apac|latam|europe|european union)\b`)
)

// IsInternational reports whether a job is only outside the United States. A
// place it can't tell, such as "Remote", counts as in the United States.
func IsInternational(location string) bool {
	abroad := false
	for _, place := range strings.FieldsFunc(location, func(r rune) bool { return strings.ContainsRune(";•|/", r) }) {
		if usPlace.MatchString(place) || usCode.MatchString(place) {
			return false
		}
		if foreign.MatchString(place) {
			// Dublin, CA is in California; Pune, IN is not in Indiana.
			if code := usWeakCode.FindStringSubmatch(place); code != nil && code[1] != "IN" && code[1] != "DE" && code[1] != "IL" {
				return false
			}
			abroad = true
		}
	}
	return abroad
}
