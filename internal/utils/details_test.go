package utils

import (
	"reflect"
	"strings"
	"testing"

	"github.com/fr4nk3nst1ner/salarysleuth/internal/models"
)

// Wordings seen on company job boards.
func TestReadDetails(t *testing.T) {
	for text, want := range map[string]models.JobDetails{
		"5+ years of direct selling experience": {Years: 5}, "3-5 years of experience in operations": {Years: 3},
		"Minimum 7 years’ experience in IT": {Years: 7}, "3+ years of professional experience. 5+ years of Go experience, ideally at scale": {Years: 5},
		"For over 10 years our company has built experience": {}, "10+ years of experience preferred": {}, "Contracts of 2 years": {},
		"Active TS/SCI clearance required":                                                 {Clearance: "active"},
		"TS clearance required, TS/SCI highly desired":                                     {Clearance: "active"},
		"Must be eligible to hold a U.S. Top Secret clearance":                             {Clearance: "obtain"},
		"Security clearance preferred but not required":                                    {Clearance: "helpful"},
		"An active clearance may provide the opportunity for sensitive work":               {},
		"Coordinate piping routes, service clearances, and required sequencing":            {},
		"U.S. Citizenship required":                                                        {Citizen: "citizen"},
		"US Person status is required":                                                     {Citizen: "person"},
		"Applicant must be a (i) U.S. citizen or national, (ii) lawful permanent resident": {Citizen: "person"},
		"To conform to U.S. Government export regulations, applicant must be a (i) U.S. citizen or national, (ii) U.S. lawful, permanent resident (aka green card holder), (iii) Refugee under 8 U.S.C. § 1157, or (iv) Asylee under 8 U.S.C. § 1158, or be eligible to obtain the required authorizations from the U.S. Department of State.": {Citizen: "export"},
		"Applicant must either be (A) a U.S. person, defined as a (i) U.S. citizen or national, (iii) refugee under 8 U.S.C. § 1157, (B) eligible to access the information without a required export authorization, or (C) eligible and reasonably likely to obtain the required export authorization":                                        {Citizen: "export"},
		"Applicant must be a U.S. citizen or permanent resident, or eligible to obtain the required authorizations\nU.S. Person status is required":                                                                                                                                                                                            {Citizen: "person"},
		"U.S. citizenship is required\nApplicant must be a U.S. citizen or permanent resident, or eligible to obtain the required authorizations":                                                                                                                                                                                              {Citizen: "citizen"},
		"US person status required, with eligibility to obtain and maintain a US security clearance":                                                                                                                                                                                                                                           {Citizen: "person", Clearance: "obtain"},
		"We hire regardless of citizenship status as required by law":                                              {},
		"Visa sponsorship: We do sponsor visas! However, we aren't able to sponsor visas for every role":           {Visa: "yes"},
		"We are unable to provide visa sponsorship.":                                                               {Visa: "no"},
		"Applicants must have work authorization that does not now or in the future require sponsorship of a visa": {Visa: "no"},
		"Receive technology under these export laws without sponsorship for an export license or visa":             {},
		"To the attention of candidates in Mexico City: Visa sponsorship is NOT provided":                          {},
		"Work with executive sponsors at Visa":                                                                     {}, "": {},
		"If you are not authorized to work in the US, we will sponsor a visa":                                                                               {Visa: "yes"},
		"We sponsor H-1B visas at no cost to you":                                                                                                           {Visa: "yes"},
		"Bachelor's degree in engineering\nOR 2+ years of professional experience in lieu of a degree":                                                      {},
		"Bachelor's degree or 4+ years of experience":                                                                                                       {},
		"Bachelor's degree and 5+ years of experience\nOR 7+ years of professional experience in lieu of a degree":                                          {Years: 5},
		"7 years of experience with BA/BS, or 5 years with MS/MA, or 3 years with Ph.D.":                                                                    {Years: 3},
		"8+ years of experience in space, defense or another industry, including 4+ years on propulsion":                                                    {Years: 8},
		"Advanced degree and 3+ years of experience in sales; or bachelor's degree and 5+ years of experience in sales; or 9+ years of experience in sales": {Years: 3},
		"8+ years of experience, with 3+ years leading teams":                                                                                               {Years: 8},
		"Currently possesses and is able to maintain an active US Secret security clearance":                                                                {Clearance: "active"},
		"An active TS/SCI is required and must be willing to obtain polygraph":                                                                              {Clearance: "active"},
		"Active Secret clearance, or the ability to obtain one":                                                                                             {Clearance: "obtain"},
		"Must be able to obtain and hold an active Secret clearance":                                                                                        {Clearance: "obtain"},
		"No security clearance is required":                                                                                                                 {},
		"Active Top Secret or TS/SCI clearance is a significant plus":                                                                                       {Clearance: "helpful"},
		"Experience hiring candidates with US security clearances":                                                                                          {},
		"This role may require a security clearance in the future":                                                                                          {},
		"Employee Polygraph Protection Act (EPPA)":                                                                                                          {},
		"Must be able to obtain/maintain a secret level clearance":                                                                                          {Clearance: "obtain"},
		"An interim US Secret Clearance Post-Start is required":                                                                                             {Clearance: "obtain"},
		"Clearance:\nMust have a TS/SCI level clearance":                                                                                                    {Clearance: "active"},
		"We have a 25+ year track record of innovation and a reputation for finding opportunities.":                                                         {},
		"With nearly 20 years of industry contributions, we are committed to research.":                                                                     {},
		"A provider with over 20 years of experience supporting agencies.":                                                                                  {},
		"You sound like you've been in the industry for 20 years.":                                                                                          {},
		"You have less than two years of engineering experience":                                                                                            {},
		"Coders with 8+ years of experience who like live interviews":                                                                                       {Years: 8},
		"• More than 5 years of experience in security":                                                                                                     {Years: 5},
		"5+ years in security engineering, 2+ at a SaaS product company":                                                                                    {Years: 5},
		"3+ years building and operating production software at a technology company":                                                                       {Years: 3},
		"A 12 year old company with experience in retail":                                                                                                   {},
		"Certification passed within the last 3 years, sponsored by the company, and experience":                                                            {},
		"You have 2-3 years of combined Machine Learning and Product Management experience":                                                                 {Years: 2},
		"Our team has 60 years of combined experience":                                                                                                      {},
		"At least eight years of progressively responsible IT experience":                                                                                   {Years: 8},
		"Minimum of fifteen (15) years of cybersecurity experience":                                                                                         {Years: 15},
		"10+ YoE (post-BS/MS) in a product-focused role":                                                                                                    {Years: 10},
		"Minimum 4 years of experience in security—bonus points if you've worked in startups":                                                               {Years: 4},
		"BS and ten (10) years of experience; MS with eight (8) years of experience; PhD with five (5) years of experience":                                 {Years: 5},
		"Master's degree and six (6) years of experience OR\nBachelor's degree and eight (8) years of experience OR\nHigh School diploma and twelve (12) years of experience": {Years: 6},
		"Bachelor's degree and eight years of experience. Alternatively, a Master's degree and six years of experience":                                                       {Years: 6},
		"Bachelor's degree and 5+ years of experience\n8+ years of experience leading teams":                                                                                  {Years: 8},
		"Three to seven years of experience in sales":                                                                      {Years: 3},
		"Three (3) to four (4) years of experience in sales":                                                               {Years: 3},
		"You have up to two years of experience":                                                                           {},
		"Options with a 10-year exercise window in a well-funded company (5+ years of runway) and experience":              {},
		"Desired qualifications:\n• 8+ years of security work":                                                             {Years: 8, Needs: []string{"8+ years of security work"}},
		"Requirements:\n• 5+ years of security work\nDesired:\n• 8+ years of security work":                                {Years: 5, Needs: []string{"5+ years of security work"}},
		"Preferred:\n• US Citizenship is required\n• Active Secret clearance":                                              {Citizen: "citizen", Clearance: "helpful"},
		"Preferred:\n• US citizenship":                                                                                     {},
		"US Citizenship is required for all positions with a government clearance and certain other restricted positions.": {},
		"CLEARANCE REQUIRED FOR START: No":                                                                                 {},
		"CLEARANCE REQUIRED FOR START: Yes\nCLEARANCE TYPE: Secret\nAbility to obtain a Secret clearance":                  {Clearance: "active"},
		"CLEARANCE REQUIRED FOR START: No\nMust be able to obtain a Secret clearance":                                      {Clearance: "obtain"},
		"Must be a US citizen (proof of citizenship required)":                                                             {Citizen: "citizen"},
		"Is US citizenship required? No.":                                                                                  {},
		"A Secret clearance will be required on day one":                                                                   {Clearance: "active"},
		"A Secret clearance will be required for this position":                                                            {Clearance: "obtain"},
		"Will you now or in the future require visa sponsorship? Yes or No":                                                {},
		"Do you require visa sponsorship? No":                                                                              {},
		"We do not sponsor visas for this role or roles outside the US":                                                    {Visa: "no"},
		"20+ years of combined experience on our team":                                                                     {},
		"We've spent 10 years focused on security":                                                                         {},
		"Fixed-term contract of 2 years working in our team":                                                               {},
		"Must be willing to take a polygraph to receive a TS/SCI clearance":                                                {Clearance: "obtain"},
		"Ability to obtain a polygraph and TS/SCI clearance":                                                               {Clearance: "obtain"},
		"Security clearance (active TS/SCI level clearance strongly preferred)":                                            {Clearance: "helpful"},
		"10+ years of security experience (nice to have, strongly preferred)":                                              {},
		"You'll go above and beyond our minimum requirements if you...\n• Hold an active TS/SCI security clearance":        {Clearance: "helpful"},
		"We consider only applicants with current security clearances and those eligible to obtain one":                    {Clearance: "obtain"},
		"Option 1: Bachelor's degree and 3 years' experience in software.\nOption 2: 5 years' experience in software.":     {Years: 3},
		"There is no citizenship requirement":                                                                              {},
		"Access rules, which may include US citizenship":                                                                   {},
		"View our Purpose, Inclusion and Citizenship Report":                                                               {},
		"US national security agencies must be served":                                                                     {},
		"This role requires US citizenship or permanent residency":                                                         {Citizen: "person"},
		"US citizenship is required\nProof of US citizenship or other documents":                                           {Citizen: "citizen"},
		"Active Secret security clearance (Top Secret preferred)":                                                          {Clearance: "active"},
		"Active Secret clearance with the US government (preferred)":                                                       {Clearance: "helpful"},
		"Ability to obtain a US security clearance (US citizenship may be required)":                                       {Clearance: "obtain"},
		"Must have a TS/SCI clearance and ability to obtain a CI Polygraph":                                                {Clearance: "active"},
		"Must be able to obtain a TS/SCI clearance with polygraph":                                                         {Clearance: "obtain"},
		"Requirements:\n• Security Clearance":                                                                              {},
		"You must have an active TS/SCI level clearance":                                                                   {Clearance: "active"},
		"TS/SCI clearance required for specific roles":                                                                     {},
		"Must either have an active Secret clearance or be able to obtain one\nActive Secret clearance":                    {Clearance: "obtain"},
		"Is this role eligible for immigration sponsorship? No.":                                                           {Visa: "no"},
		"We are unable to sponsor visas for roles outside of engineering":                                                  {},
		"5+ years of experience in overseas security contracting":                                                          {Years: 5},
		"This is a 2 year contract for people with experience":                                                             {},
		"7+ years of combined experience in product roles":                                                                 {Years: 7},
		"10+ years of security experience (software experience preferred)":                                                 {Years: 10},
		"10+ years of security experience (strongly preferred)":                                                            {},
		"8+ years using Python": {Years: 8},
		"US citizenship with 7+ years of residency, supporting contracts, is required":                                                {Citizen: "citizen"},
		"Bachelor's degree with 8+ years of security experience required; or\nSecondary school with 12+ years of security experience": {Years: 8},
		"3+ years of software experience, with security experience a plus and/or\n5+ years of detection experience":                   {Years: 3},
		"4-8+ years of product experience, including data residency work":                                                             {Years: 4},
		"We have over 25 years of experience": {},
		"UK citizenship required":             {}, "Right to work in Ireland, or EU/UK citizenship": {}, "US or Japanese citizenship": {},
		"ADDITIONAL REQUIREMENTS:\nThis position requires successfully obtaining a Top Secret Security Clearance": {Clearance: "obtain", Needs: []string{"This position requires successfully obtaining a Top Secret Security Clearance"}},
	} {
		got := ReadDetails(text)
		if got == nil {
			got = &models.JobDetails{}
		}
		if !reflect.DeepEqual(*got, want) {
			t.Errorf("%q\n got %+v\nwant %+v", text, *got, want)
		}
	}
}

func TestReadDetailsKeepsTheFirstNeeds(t *testing.T) {
	page := `&lt;h2&gt;About us&lt;/h2&gt;&lt;p&gt;We make things that people like a lot.&lt;/p&gt;&lt;h3&gt;What you&#39;ll need:&lt;/h3&gt;&lt;ul&gt;&lt;li&gt;4+ years of experience with Go &amp;amp; C++&lt;/li&gt;&lt;li&gt;` + strings.Repeat("Strong é ", 40) + `&lt;/li&gt;&lt;/ul&gt;&lt;h3&gt;Nice to have:&lt;/h3&gt;&lt;ul&gt;&lt;li&gt;12+ years of experience and a security clearance&lt;/li&gt;&lt;/ul&gt;`
	got := ReadDetails(page)
	if got == nil || got.Years != 4 || got.Clearance != "helpful" || len(got.Needs) != 2 || got.Needs[0] != "4+ years of experience with Go & C++" {
		t.Fatalf("%+v", got)
	}
	if need := got.Needs[1]; len(need) > maxNeedLength+3 || !strings.HasSuffix(need, "…") || strings.ToValidUTF8(need, "?") != need {
		t.Errorf("%q", need)
	}
}

// A short item of a list must not be taken for a heading.
func TestReadDetailsTellsItemsFromHeadings(t *testing.T) {
	got := ReadDetails("<p>PREFERRED SKILLS:</p><ul><li>Cloud virtualization experience</li><li>Active Top Secret clearance</li><li>9+ years of experience</li></ul>")
	if got == nil || got.Clearance != "helpful" || got.Years != 0 {
		t.Errorf("%+v", got)
	}
	got = ReadDetails("Requirements\n- Master's degree preferred\n- 6+ years of experience")
	if got == nil || got.Years != 6 {
		t.Errorf("%+v", got)
	}
}
