package utils

import "testing"

func TestFindSalaryInText(t *testing.T) {
	for text, want := range map[string]string{
		"Annual Salary $320,000—$405,000 USD Logistics":                                                 "$320,000 - $405,000",
		"Compensation Range: $158.4K - $320K":                                                           "$158,400 - $320,000",
		"$158,400.00/yr - $320,000.00/yr":                                                               "$158,400 - $320,000",
		"$65.00/hr - $125.00/hr":                                                                        "$65 - $125/hr",
		"Pay: $22.50 to $30 per hour":                                                                   "$22.50 - $30/hr",
		"Hiring Range in USD from: $80,100 - $187,000 per year":                                         "$80,100 - $187,000",
		"range for this position is $120,000 to $155,000. Final":                                        "$120,000 - $155,000",
		"Security Engineer 💰 $325–375K base + 30% bonus + RSUs ($1.2–1.4M TC)":                          "$325,000 - $375,000",
		"&lt;span&gt;$300,000&lt;/span&gt;&lt;span&gt;&amp;mdash;&lt;/span&gt;&lt;span&gt;$320,000 USD": "$300,000 - $320,000",
		"<b>£90,000</b> - <b>£120,000</b>":                                                              "£90,000 - £120,000",
		"The base salary is $150,000 for this role":                                                     "$150,000",
		"$95,000 per year":                  "$95,000",
		"Pay Range $152,405 - $152,405 USD": "$152,405",
		"Bug bounty payouts from $50,000 to $250,000. Base salary $180,000 - $220,000":          "$180,000 - $220,000",
		"manage budgets of $500,000 - $1,000,000 and more, salary range is $150,000 - $190,000": "$150,000 - $190,000",
		"$25,000 to $50,000 referral bonus. Base pay $160,000 - $190,000":                       "$160,000 - $190,000",
		"Tuition assistance up to $25,000 per year":                                             "",
		"CA$120,000 - CA$150,000 per year":                                                      "CA$120,000 - CA$150,000",
		"the estimated pay rate is $725,000 ISK per month":                                      "",
		"Salary: $120,000 - $150,000 CAD":                                                       "CA$120,000 - CA$150,000",
		"US$140,000 - US$210,000":                                                               "$140,000 - $210,000",
		"$140,000 - $210,000 bonus eligible":                                                    "$140,000 - $210,000",
		"Pay rate $40/hr":                                                                       "$40/hr",
		"Wintrust is a $66 billion financial institution":                                       "",
		"grown from $0 to approximately $1 billion in run rate":                                 "",
		"We raised $50,000 - $70,000 in funding":                                                "",
		"Estimated annual salary of 157,000 - 216,000 USD For New York":                         "$157,000 - $216,000",
		"APPLY TODAY! 122,200.00 - 152,750.00 - 183,300.00 USD Annual":                          "$122,200 - $183,300",
		"Salary: USD 120,000 - 150,000":                                                         "$120,000 - $150,000",
		"$122,200 - $183,300 USD":                                                               "$122,200 - $183,300",
		"CA$120,000 - 150,000 USD":                                                              "CA$120,000 - CA$150,000",
		"Hourly Range $57.70 — $70.68 USD":                                                      "$57.70 - $70.68/hr",
		"Hourly Rate: $60 — $60 USD":                                                            "$60/hr",
		"The hourly rate for this internship is $55.00. This":                                   "$55/hr",
		"serving 10,000 - 20,000 customers":                                                     "",
		"a budget of 200,000 - 300,000 USD":                                                     "",
		"Annual Salary: $1 — $2 USD":                                                            "",
		"a $25,000 sign-on bonus":                                                               "",
		"total compensation includes a $25,000 sign-on bonus":                                   "",
		"401k, $500 stipend":                                                                    "",
		"":                                                                                      "",
	} {
		if got := FindSalaryInText(text); got != want {
			t.Errorf("%q: got %q, want %q", text, got, want)
		}
	}
}

func TestIsInternational(t *testing.T) {
	for _, place := range []string{"", "Remote", "United States", "Washington, D.C.", "Palo Alto, CA", "Remote - US: Select locations", "Atlanta (Remote Friendly)", "Dublin, CA", "Paris, TX", "London, KY", "Albuquerque, New Mexico", "Remote - USA", "San Francisco, CA • New York, NY • United States", "Toronto, Canada; New York, NY", "Flexible", "Greater St. Louis", "Vancouver, WA", "Geneva, IL", "Lebanon, IN", "Warsaw, IN", "Zürich, CH; San Francisco, CA"} {
		if IsInternational(place) {
			t.Errorf("%q is in the United States or unknown", place)
		}
	}
	for _, place := range []string{"Vancouver, BC", "Tokyo, Japan", "Remote - Mexico", "Canada", "Pune, IN", "Pune, Maharashtra", "Remote, Israel; Remote, Poland; Remote, United Kingdom", "Remote Canada", "Luxembourg", "Dublin", "Flexible - Italy", "Buenos Aires office", "Canada - Remote (ON, AB, BC, or NS Only)", "Berlin, DE", "London, England, United Kingdom", "Toronto, ON, CA", "Vancouver, BC, CA", "Milan, MI, Italy", "Perth, WA, Australia", "Florianópolis, SC, Brazil", "São Paulo", "Tel Aviv, IL", "Reykjavík", "Latin America", "Zagreb, HRV", "Greater Glasgow Area"} {
		if !IsInternational(place) {
			t.Errorf("%q is outside the United States", place)
		}
	}
}

func TestTitleMatches(t *testing.T) {
	const search = `Offensive Security|"red team"|"attack engineer"`
	for title, want := range map[string]bool{"Security Analyst": false, "Security Engineer, Offensive Security": true, "Red Team Lead": true, "Staff Attack Engineer, External": true, "Software Engineer": false, "Team Lead": false} {
		if TitleMatches(title, search) != want {
			t.Errorf("%q: want %v", title, want)
		}
	}
	if TitleMatches("Marketing Manager", "Product Manager") || !TitleMatches("Manager, Product", "Product Manager") || !TitleMatches("Support Specialist", "IT Support") || !TitleMatches("Penetration Tester", "penetration testing") || !TitleMatches("Red Team Lead", "“red team”") || TitleMatches("Anything", `"""`) {
		t.Error("all longer words must appear")
	}
}
