package utils

import (
	"fmt"
	"sort"
	"strings"
)

// topPayingCompanies is a fixed list of names from March 2025.
var topPayingCompanies = map[string]bool{
	"affirm": true, "airbnb": true, "airtable": true, "alibaba": true, "amazon": true,
	"amplitude": true, "andurilindustries": true, "angellist": true, "applovin": true, "apple": true,
	"aquatic": true, "boschglobal": true, "brex": true, "bridgewaterassociates": true,
	"broadcom": true, "bytedance": true, "calicolifesciences": true, "chairesearch": true,
	"characterai": true, "chronosphere": true, "circle": true, "citadel": true, "classdojo": true,
	"cloudkitchens": true, "clubhouse": true, "coinbase": true, "coupang": true, "cruise": true,
	"databricks": true, "discord": true, "docusign": true, "doordash": true, "dropbox": true,
	"f5networks": true, "meta": true, "faire": true, "fidelityinvestments": true, "figma": true,
	"fiverings": true, "fordmotor": true, "google": true, "hudsonrivertrading": true, "imc": true,
	"instacart": true, "intuit": true, "janestreet": true, "latitudeai": true, "leidos": true,
	"linkedin": true, "microsoft": true, "millennium": true, "mystenlabs": true, "netflix": true,
	"notion": true, "nuro": true, "oldmission": true, "openai": true, "opensea": true,
	"optiver": true, "oracle": true, "pdtpartners": true, "pagebites": true, "pinterest": true,
	"plaid": true, "proofpoint": true, "radixtrading": true, "reddit": true, "remitly": true,
	"rippling": true, "robinhood": true, "roblox": true, "roku": true, "slack": true, "snap": true,
	"snowflake": true, "stackav": true, "stripe": true, "stubhub": true, "tgsmanagement": true,
	"theblock": true, "theshawgroup": true, "thumbtack": true, "toyotaresearchinstitute": true,
	"twitch": true, "twosigma": true, "usbank": true, "uber": true, "vaticinvestments": true,
	"waymo": true, "wovenplanetgroup": true,
}

// NormalizeCompanyName normalizes a company name for comparison
func NormalizeCompanyName(name string) string {
	// Convert to lowercase
	normalized := strings.ToLower(name)

	// Special case for Facebook/Meta
	if normalized == "facebook" {
		return "meta"
	}

	// Remove common suffixes and words
	normalized = strings.ReplaceAll(normalized, " ", "")
	normalized = strings.ReplaceAll(normalized, ".", "")
	normalized = strings.ReplaceAll(normalized, ",", "")
	normalized = strings.ReplaceAll(normalized, "inc", "")
	normalized = strings.ReplaceAll(normalized, "corp", "")
	normalized = strings.ReplaceAll(normalized, "technologies", "")
	normalized = strings.ReplaceAll(normalized, "technology", "")
	normalized = strings.ReplaceAll(normalized, "llc", "")
	normalized = strings.ReplaceAll(normalized, "ltd", "")

	return normalized
}

// IsTopPayingCompany checks if a company is in the list of top paying companies
func IsTopPayingCompany(company string) bool {
	return topPayingCompanies[NormalizeCompanyName(company)]
}

// PrintTopPayingCompanies prints the list of top paying companies
func PrintTopPayingCompanies() {
	names := make([]string, 0, len(topPayingCompanies))
	for name := range topPayingCompanies {
		names = append(names, name)
	}
	sort.Strings(names)
	fmt.Println("\nTop paying companies for software engineers in the US (March 2025):")
	for i, name := range names {
		fmt.Printf("%d. %s\n", i+1, name)
	}
}
