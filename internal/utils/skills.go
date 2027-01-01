package utils

import (
	"regexp"
	"sort"
	"strings"
)

const maxSkills = 12

// skillNames lists each skill as shown, then other ways to write it. Case, and
// hyphens or slashes between words, make no difference.
var skillNames = []string{
	// Languages
	"Python", "JavaScript|java script|ES6", "TypeScript", "Java", "Kotlin", "Scala", "C++|cpp|c plus plus", "C#|c sharp", "Golang>Go", "PHP", "Perl", "Haskell", "Elixir", "Erlang", "Clojure", "Objective-C|objective c",
	"Bash|bash scripting|shell scripting|shell scripts|unix shell", "PowerShell|power shell", "SQL|T-SQL|PL/SQL", "MATLAB", "Lua", "Solidity", "Verilog|SystemVerilog", "VHDL", "HTML|HTML5", "CSS|CSS3", "GraphQL", "Fortran", "COBOL", "Rustlang>Rust",
	// Web and mobile
	"React|ReactJS|React.js", "React Native", "Next.js|NextJS", "Angular|AngularJS", "Vue|Vue.js|VueJS", "Svelte", "Node.js|NodeJS|Node JS", "Django", "FastAPI|fast api", "Ruby on Rails|rails", "Spring Boot", "ASP.NET|asp.net core", ".NET|dotnet|.net core|.net framework", "Laravel", "Tailwind|TailwindCSS|tailwind css", "WebAssembly|WASM", "WebGL", "SwiftUI", "Jetpack Compose", "Android", "iOS", "Flutter", "gRPC", "Protobuf|protocol buffers",
	"REST APIs|restful apis|rest api|restful api|restful services|restful web services|restful",
	// Data and machine learning
	"PostgreSQL|postgres", "MySQL", "SQL Server|MSSQL|microsoft sql server", "MongoDB|mongo", "Redis", "Cassandra", "DynamoDB", "Elasticsearch|elastic search", "OpenSearch", "ClickHouse", "Snowflake", "BigQuery|big query", "Redshift", "Databricks", "Apache Spark|PySpark|spark sql|spark streaming", "Hadoop", "Apache Flink|Flink", "Kafka|apache kafka", "RabbitMQ", "Airflow|apache airflow", "Dagster", "dbt", "Apache Iceberg|Iceberg", "Trino", "Hive", "Fivetran", "Tableau", "Power BI|powerbi", "Looker|LookML", "Pandas", "NumPy", "scikit-learn|sklearn", "PyTorch", "TensorFlow", "JAX", "Hugging Face|huggingface", "LangChain", "Machine learning", "Deep learning", "Computer vision", "NLP|natural language processing", "LLMs|LLM|large language models|large language model", "RAG|retrieval augmented generation", "Reinforcement learning", "MLOps|ML Ops", "CUDA", "ETL|ELT", "Data modeling|data modelling", "Data warehousing", "A/B testing|ab testing|a b testing", "Statistics|statistical analysis|statistical modeling", "Causal inference", "SAS", "SPSS",
	// Cloud and infrastructure
	"AWS|amazon web services", "Azure|microsoft azure", "GCP|google cloud platform|google cloud", "Kubernetes|K8s", "Docker", "Terraform", "Pulumi", "CloudFormation|cloud formation", "Ansible", "ArgoCD|argo cd", "Helm charts>Helm", "Jenkins", "GitHub Actions", "GitLab|gitlab ci", "CircleCI", "CI/CD|continuous integration|ci cd pipelines", "Git", "Bazel", "Linux|unix|ubuntu|RHEL|red hat enterprise linux", "Windows Server", "VMware|vsphere", "OpenStack", "OpenShift", "Istio", "Envoy", "Nginx", "Prometheus", "Grafana", "Datadog", "Splunk", "New Relic", "OpenTelemetry", "HashiCorp Vault", "Microservices|microservice", "Serverless", "Distributed systems", "Slurm", "InfiniBand", "eBPF", "TCP/IP", "DNS", "BGP", "Networking protocols", "Infrastructure as code|IaC",
	// Security
	"Penetration testing|pentesting|pen testing|penetration tests", "Red teaming|red team operations|red team", "Threat modeling|threat modelling|threat models", "Threat hunting", "Threat intelligence", "Incident response", "Digital forensics|DFIR", "Malware analysis", "Reverse engineering", "Vulnerability management", "Vulnerability research", "Data loss prevention|DLP", "Supply chain security|software supply chain|software supply chain security|supply chain attacks|supply chain attack|supply chain compromise|supply chain compromises", "Exploit development", "Fuzzing", "Cryptography", "SIEM", "SOAR", "EDR|XDR", "IAM|identity and access management", "Zero trust", "OWASP|owasp top 10|owasp top ten", "MITRE ATT&CK|att&ck", "Burp Suite|burp", "Metasploit", "Cobalt Strike", "Nmap", "Wireshark", "Ghidra", "IDA Pro", "Nessus|tenable", "Qualys", "CrowdStrike", "Microsoft Sentinel|azure sentinel", "Wiz", "SAST", "DAST", "YARA", "KQL", "Active Directory", "Okta", "SAML", "OAuth|OAuth2", "OIDC|openid connect", "PKI", "NIST|nist csf|nist 800 53|nist 800 171", "ISO 27001", "SOC 2|soc2", "FedRAMP", "CMMC", "PCI DSS|PCI", "HIPAA", "GDPR", "OSCP", "CISSP", "Jamf", "Intune",
	// Product, business and design
	"Jira", "Confluence", "Figma", "Agile|scrum", "Roadmapping|product roadmaps|product roadmap|roadmaps", "User research|customer research", "Go-to-market|gtm strategy", "Amplitude", "Mixpanel", "Google Analytics", "Salesforce|SFDC", "HubSpot", "Marketo", "SAP", "NetSuite", "Workday", "ServiceNow", "Product analytics", "Pricing strategy",
	// Hardware and systems
	"Embedded systems|embedded software", "Embedded C", "RTOS", "FPGA|FPGAs", "ROS|ROS2|ros 2", "SolidWorks", "AutoCAD", "Altium", "LabVIEW", "Simulink", "CAN bus", "Unreal Engine", "OpenGL", "Vulkan",
	// Other work
	"Microsoft Excel|ms excel|advanced excel", "Google Sheets", "QuickBooks", "Financial modeling|financial modelling", "GAAP", "CAD", "Six Sigma|lean six sigma", "PMP", "EHR|EHR systems|electronic health records|electronic health record|electronic medical records|electronic medical record",
	// Accounting and finance
	"General ledger", "Accounts payable", "Accounts receivable", "Payroll|payroll processing", "Bookkeeping", "Month-end close|month end closing|monthly close", "Account reconciliation|account reconciliations|bank reconciliations|balance sheet reconciliations", "Revenue recognition|ASC 606", "SOX|sarbanes oxley", "IFRS", "Financial reporting", "FP&A", "Budgeting|budget management", "Internal controls", "Tax preparation|tax returns|tax compliance", "Public accounting", "Cost accounting", "Underwriting", "ERP|ERP systems|ERP system", "Anaplan", "Sage Intacct", "Xero", "ADP", "Coupa", "SAP Concur", "CPA", "CFA",
	// Sales and support
	"CRM|CRM software|CRM systems|customer relationship management", "Account management", "Business development", "Cold calling|cold calls", "Prospecting|sales prospecting", "Lead generation", "Enterprise sales", "B2B sales", "SaaS sales", "Retail sales", "MEDDPICC|MEDDIC", "Salesloft", "ZoomInfo", "LinkedIn Sales Navigator|sales navigator", "Customer service|customer support", "Call center|contact center|call centers", "Help desk|helpdesk", "Zendesk", "Freshdesk",
	// Marketing and design
	"SEO|search engine optimization", "Search engine marketing|paid search", "Google Ads|google adwords", "Meta Ads|facebook ads", "Content marketing", "Email marketing", "Social media marketing|social media management|social media strategy|social media strategies|social media campaigns|social media content", "Copywriting", "Demand generation", "Marketing automation", "Product marketing", "Growth marketing", "Lifecycle marketing", "Account-based marketing", "Event planning|event management", "Public relations|media relations", "Market research", "E-commerce|ecommerce", "Shopify", "WordPress", "Webflow", "Mailchimp", "Klaviyo", "Canva", "Adobe Creative Suite|adobe creative cloud|creative suite", "Photoshop|adobe photoshop", "Adobe Illustrator", "InDesign|adobe indesign", "Premiere Pro|adobe premiere pro|adobe premiere", "After Effects|adobe after effects", "Graphic design", "Motion design|motion graphics", "Visual design", "Interaction design", "Design systems", "Video editing",
	// Hiring and people
	"Full-cycle recruiting|full cycle recruitment|full life cycle recruiting", "Technical recruiting", "Applicant tracking systems|applicant tracking system|ATS", "LinkedIn Recruiter", "HRIS", "Employee relations", "Benefits administration", "Workforce planning", "SHRM|SHRM CP|SHRM SCP", "PHR|SPHR",
	// Law
	"Contract drafting|drafting contracts", "Contract negotiation|contract negotiations|negotiating contracts", "Contract lifecycle management|CLM", "Legal research", "Litigation", "Intellectual property", "Corporate governance", "M&A|mergers and acquisitions", "CCPA|CPRA", "Data privacy|data privacy laws|data protection laws|data protection law|data protection regulations", "E-discovery|ediscovery", "Westlaw", "LexisNexis|lexis nexis", "Bar admission|state bar", "Paralegal certificate|paralegal certification",
	// Teaching
	"Lesson planning|lesson plans", "Classroom management", "Curriculum development|curriculum design", "Instructional design", "Special education|IEP|IEPs", "Early childhood education", "Learning management systems|learning management system|LMS", "Teaching license|teaching certificate|teaching certification|teacher certification|teaching credential",
	// Health care
	"Patient care", "Medication administration|administering medications|administer medications", "Vital signs", "Phlebotomy|venipuncture", "Wound care", "IV therapy", "Patient education", "Care coordination", "Case management", "Critical care|ICU", "Behavioral health", "Telehealth|telemedicine", "Infection control|infection prevention", "Medical terminology", "Medical billing", "Medical coding", "ICD-10", "CPT codes|CPT coding", "Clinical trials|clinical trial", "Cerner", "BLS|basic life support", "Advanced cardiac life support>ACLS|ACLS certified|ACLS certification", "Pediatric advanced life support>PALS|PALS certified|PALS certification", "CPR", "First aid", "RN license|registered nurse|registered nurses|RN", "LPN license|licensed practical nurse|LPN", "CNA|certified nursing assistant", "Medical assistant certification|certified medical assistant|registered medical assistant", "EMT|emergency medical technician", "Acute care", "Crisis intervention",
	// Trades, building and making
	"Blueprint reading|blueprints|read blueprints|reading blueprints", "Electrical schematics|wiring diagrams", "National Electrical Code|NEC", "NFPA 70E", "Electrician license|journeyman electrician|master electrician|licensed electrician", "HVAC|HVACR", "Refrigeration", "EPA 608|epa section 608", "Plumbing", "Carpentry", "Welding", "MIG welding|GMAW", "TIG welding|GTAW", "Stick welding|SMAW", "Flux-core welding|FCAW", "PLC|PLCs|programmable logic controllers|PLC programming", "SCADA", "CNC|CNC machining|CNC machines|CNC programming", "GD&T", "Sheet metal", "Soldering", "Hydraulics|hydraulic systems", "Pneumatics|pneumatic systems", "Preventive maintenance|preventative maintenance", "Computerized maintenance management system>CMMS|computerized maintenance management systems", "Power tools", "Multimeters|multimeter", "Oscilloscopes|oscilloscope", "Siemens NX", "Creo|PTC creo", "CATIA", "Fusion 360", "3D printing|additive manufacturing", "Injection molding", "Finite element analysis|FEA", "CFD|computational fluid dynamics", "Construction management", "Construction estimating|cost estimating", "Building codes|building code", "MEP", "Revit|autodesk revit", "BIM", "Procore", "Bluebeam", "Primavera|primavera P6", "OSHA|OSHA regulations|OSHA standards", "OSHA 10", "OSHA 30",
	// Quality, supplies and transport
	"Quality control", "ISO 9001", "AS9100", "FMEA|PFMEA|DFMEA", "Statistical process control|SPC", "PPAP", "APQP", "CAPA", "GMP|cGMP|good manufacturing practices", "HACCP", "Lean manufacturing", "5S", "Supply chain management|supply chain", "Strategic sourcing", "Procurement", "Vendor management|supplier management", "Inventory management|inventory control", "Demand planning", "MRP|material requirements planning", "PLM|product lifecycle management", "Warehouse management systems|warehouse management system|warehouse management|WMS", "Shipping and receiving", "Logistics management|logistics coordination|logistics operations|transportation logistics", "SAP Ariba|ariba", "Forklift|forklifts|forklift certification|forklift certified", "CDL|CDL A|class A CDL|CDL class A",
	// Shops and kitchens
	"Food safety", "ServSafe", "Food preparation|food prep", "Menu planning|menu development", "Bartending", "Cash handling", "POS systems|POS system|point of sale|POS", "Merchandising|visual merchandising", "Loss prevention",
	// Offices
	"Microsoft Office|ms office", "PowerPoint|microsoft powerpoint|ms powerpoint", "Microsoft Word|ms word", "Microsoft Project|ms project", "Google Workspace|g suite|google suite", "Smartsheet", "Asana", "Project management", "Calendar management", "Travel arrangements|travel coordination|travel planning", "Expense reports|expense reporting", "Data entry", "Property management", "Spanish|bilingual spanish", "Mandarin", "American Sign Language",
}

// wordSkills are also ordinary words or letters. They count only as written
// here, as an item in a list, next to another skill or a word like "programming".
var wordSkills = map[string]string{
	"Go": "Go", "GO": "Go", "R": "R", "C": "C", "Rust": "Rust", "Swift": "Swift", "Ruby": "Ruby", "Dart": "Dart", "Julia": "Julia", "Spark": "Apache Spark",
	"Spring": "Spring Boot", "Flask": "Flask", "Express": "Express", "Chef": "Chef", "Puppet": "Puppet", "Helm": "Helm", "Vault": "HashiCorp Vault", "Consul": "Consul", "Nomad": "Nomad",
	"Excel": "Microsoft Excel", "Unity": "Unity", "Sentinel": "Microsoft Sentinel", "Presto": "Presto", "Beam": "Apache Beam", "Segment": "Segment", "Ray": "Ray", "Argo": "ArgoCD", "Falco": "Falco", "Illustrator": "Adobe Illustrator", "Epic": "Epic EHR", "ACLS": "ACLS", "PALS": "PALS", "CMMS": "CMMS", "NX": "Siemens NX", "Gong": "Gong", "Word": "Microsoft Word", "Outlook": "Microsoft Outlook", "Cypress": "Cypress", "Playwright": "Playwright", "Selenium": "Selenium",
}

var (
	skillsByWords = make(map[string]string)
	longestSkill  = 1
	skillWord     = regexp.MustCompile(`\.?[\p{L}\p{N}][\p{L}\p{N}+#&]*(?:\.[\p{L}\p{N}][\p{L}\p{N}+#]*)*`)
	languageHint  = regexp.MustCompile(`(?i)\b(?:programming|languages?|coding|code in|scripting|written in|proficien\w+|fluen\w+|developer|frameworks?|required|a plus)\b`)
	listBefore    = regexp.MustCompile(`(?i)^$|[,/(:;|•]\s*$|\b(?:and|or|of|in|with|as|using|like|e\.g\.,?|knows?|modern)\s*$`)
	listAfter     = regexp.MustCompile(`(?i)^\s*(?:[,/):;|.•]|$|\(|(?:and|or|programming|language|languages|developer|development|code|experience|for|scripting|preferred|required|is|are|skills)\b)`)
	softLine      = regexp.MustCompile(`(?i)\b(?:experience|experienced|proficien\w+|knowledge|familiar\w*|expertise|expert|skills?|fluen\w+|hands-on|understanding|background in)\b`)
	employerPart  = regexp.MustCompile(`(?i)^(?:about|why|how|life at|join)\b`)
	askedInText   = regexp.MustCompile(`(?i)\b(?:experience|proficien\w+|knowledge|familiar\w*|expertise|expert|skills?|fluen\w+|hands-on|understanding|background|stack)\b[^.]{0,60}\b(?:in|with|of|using|like|is|on)\b`)
	studyFields   = map[string]bool{"Statistics": true, "Machine learning": true, "Computer vision": true, "Cryptography": true, "NLP": true,
		"Supply chain management": true, "Construction management": true, "Project management": true, "Graphic design": true, "Public relations": true, "Special education": true, "Early childhood education": true, "Instructional design": true, "Interaction design": true, "Visual design": true, "Procurement": true}
	// Also names of teams that other jobs work with, which isn't asking for the skill.
	teamNames     = map[string]bool{"Product marketing": true, "Procurement": true, "Customer service": true, "Business development": true, "Supply chain management": true, "Payroll": true}
	withTeams     = regexp.MustCompile(`(?i)\b(?:partner|work|collaborat|coordinat|interfac|align|liais|communicat|relationship|influenc)\w*\b.*\b(?:with|across|between|to)\b|\bcross[- ]functional|\bteams\b|\bstakeholders\b`)
	aboutApplying = regexp.MustCompile(`(?i)\bby (?:submitting|applying)\b`)
	aboutEmployer = regexp.MustCompile(`(?i)\b(?:equal (?:employment )?opportunity|qualified applicants|without regard to|compensation|pay range|base salary|our (?:mission|customers|values|culture)|we(?:'re| are) (?:growing|scaling|on a mission|building)|is (?:a|the|an) (?:[\w-]+ ){0,4}(?:company|leader|platform)|is (?:committed|developing|growing)|every (?:\w+ )?employee|people from all|encourage you to apply|research papers|ecosystem required|we released)\b`)
	otherHeading  = regexp.MustCompile(`(?i)\b(?:benefits?|perks|compensation|what we offer|we offer|equal|why (?:join|you|us|work)|salary|pay|our (?:culture|values|team|mission|story|company|commitment)|how we|who we are|about (?:us|the (?:company|team|role|job|opportunity))|responsibilit\w+|what you(?:'ll| will) (?:do|be doing)|the (?:role|team|opportunity)|location|travel|privacy|accommodations?|interview|apply|legal|export|disclaimer|additional information)\b`)
)

func init() {
	for _, names := range skillNames {
		name, others, _ := strings.Cut(names, "|")
		if alias, shown, found := strings.Cut(name, ">"); found {
			name, others = shown, alias+"|"+others
			names = others
		}
		for _, written := range strings.Split(names, "|") {
			if written == "" {
				continue
			}
			words := skillWord.FindAllString(strings.ToLower(written), -1)
			skillsByWords[strings.Join(words, " ")] = name
			longestSkill = max(longestSkill, len(words))
		}
	}
}

type skillReader struct {
	required, extra, other map[string]int // Skill to how early it came.
	order                  int
	listed, over           bool // In this part, a list was seen, and it ended.
}

func newSkillReader() *skillReader {
	return &skillReader{required: make(map[string]int), extra: make(map[string]int), other: make(map[string]int)}
}

// heading starts another part of the description.
func (r *skillReader) heading() { r.listed, r.over = false, false }

func (r *skillReader) read(item descriptionLine, asked, extra bool) {
	if aboutApplying.MatchString(item.text) {
		return
	}
	if item.bullet {
		r.listed = true
	} else if aboutEmployer.MatchString(item.text) || len(item.text) < 60 && employerPart.MatchString(item.text) {
		r.over = r.over || r.listed
		return
	} else if r.listed && len(item.text) > 90 {
		r.over = true // Employers close with a paragraph about themselves.
	}
	if r.over {
		asked, extra = false, false
	}
	text := strings.NewReplacer("e.g. ", "e.g., ", "i.e. ", "i.e., ", "HVAC/R", "HVAC").Replace(item.text)
	if !asked && !extra && (!softLine.MatchString(text) || !item.bullet && !askedInText.MatchString(text)) {
		return // The employer describing its product or the work.
	}
	for _, sentence := range sentences.Split(text, -1) {
		into := r.other
		if extra || asked && optionalWord.MatchString(sentence) {
			into = r.extra
		} else if asked {
			into = r.required
		}
		study, teams := degreeWord.MatchString(sentence), withTeams.MatchString(sentence)
		for _, name := range skillsIn(sentence) {
			if _, found := into[name]; !found && !(study && studyFields[name]) && !(teams && teamNames[name]) {
				into[name] = r.order
				r.order++
			}
		}
	}
}

// skills lists what is required first, then what helps. The rest of the text
// counts only when the description has no such parts.
func (r *skillReader) skills() []string {
	var names []string
	seen := make(map[string]bool)
	add := func(found map[string]int) {
		var part []string
		for name := range found {
			if !seen[name] {
				seen[name] = true
				part = append(part, name)
			}
		}
		sort.Slice(part, func(i, j int) bool { return found[part[i]] < found[part[j]] })
		names = append(names, part...)
	}
	add(r.required)
	add(r.extra)
	if len(names) == 0 {
		add(r.other)
	}
	return names[:min(len(names), maxSkills)]
}

// skillsIn finds the skills a line names, in order.
func skillsIn(line string) []string {
	at := skillWord.FindAllStringIndex(line, -1)
	words := make([]string, len(at))
	for i, span := range at {
		words[i] = strings.ToLower(line[span[0]:span[1]])
	}
	type hit struct {
		word int
		name string
	}
	var hits []hit
	var unsure []hit
	for i := 0; i < len(words); i++ {
		found := false
		for n := min(longestSkill, len(words)-i); n > 0 && !found; n-- {
			if n > 1 && !joined(line, at[i:i+n]) {
				continue
			}
			if name := skillsByWords[strings.Join(words[i:i+n], " ")]; name != "" {
				hits = append(hits, hit{i, name})
				i += n - 1
				found = true
			}
		}
		if name := wordSkills[line[at[i][0]:at[i][1]]]; !found && name != "" && listBefore.MatchString(line[max(0, at[i][0]-40):at[i][0]]) && listAfter.MatchString(line[at[i][1]:min(len(line), at[i][1]+40)]) {
			unsure = append(unsure, hit{i, name})
		}
	}
	if len(unsure) > 0 && (len(hits) > 0 || len(unsure) > 1 || languageHint.MatchString(line)) {
		hits = append(hits, unsure...)
		sort.Slice(hits, func(i, j int) bool { return hits[i].word < hits[j].word })
	}
	names := make([]string, len(hits))
	for i, h := range hits {
		names[i] = h.name
	}
	return names
}

// joined says that only a space, hyphen or slash is between words, so that
// "Spring, Boot camp" isn't one name.
func joined(line string, at [][]int) bool {
	for i := 1; i < len(at); i++ {
		if between := line[at[i-1][1]:at[i][0]]; between != " " && between != "-" && between != "/" {
			return false
		}
	}
	return true
}
