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
	"Penetration testing|pentesting|pen testing|penetration tests", "Red teaming|red team operations|red team", "Threat modeling|threat modelling|threat models", "Threat hunting", "Threat intelligence", "Incident response", "Digital forensics|DFIR", "Malware analysis", "Reverse engineering", "Vulnerability management", "Vulnerability research", "Exploit development", "Fuzzing", "Cryptography", "SIEM", "SOAR", "EDR|XDR", "IAM|identity and access management", "Zero trust", "OWASP|owasp top 10|owasp top ten", "MITRE ATT&CK|att&ck", "Burp Suite|burp", "Metasploit", "Cobalt Strike", "Nmap", "Wireshark", "Ghidra", "IDA Pro", "Nessus|tenable", "Qualys", "CrowdStrike", "Microsoft Sentinel|azure sentinel", "Wiz", "SAST", "DAST", "YARA", "KQL", "Active Directory", "Okta", "SAML", "OAuth|OAuth2", "OIDC|openid connect", "PKI", "NIST|nist csf|nist 800 53|nist 800 171", "ISO 27001", "SOC 2|soc2", "FedRAMP", "CMMC", "PCI DSS|PCI", "HIPAA", "GDPR", "OSCP", "CISSP", "Jamf", "Intune",
	// Product, business and design
	"Jira", "Confluence", "Figma", "Agile|scrum", "Roadmapping|product roadmaps|product roadmap|roadmaps", "User research|customer research", "Go-to-market|gtm strategy", "Amplitude", "Mixpanel", "Google Analytics", "Salesforce|SFDC", "HubSpot", "Marketo", "SAP", "NetSuite", "Workday", "ServiceNow", "Product analytics", "Pricing strategy",
	// Hardware and systems
	"Embedded systems|embedded software", "Embedded C", "RTOS", "FPGA|FPGAs", "ROS|ROS2|ros 2", "SolidWorks", "AutoCAD", "Altium", "LabVIEW", "Simulink", "CAN bus", "Unreal Engine", "OpenGL", "Vulkan",
	// Other work
	"Microsoft Excel|ms excel|advanced excel", "Google Sheets", "QuickBooks", "Financial modeling|financial modelling", "GAAP", "CAD", "Six Sigma", "PMP", "EHR|electronic health records",
}

// wordSkills are also ordinary words or letters. They count only as written
// here, as an item in a list, next to another skill or a word like "programming".
var wordSkills = map[string]string{
	"Go": "Go", "GO": "Go", "R": "R", "C": "C", "Rust": "Rust", "Swift": "Swift", "Ruby": "Ruby", "Dart": "Dart", "Julia": "Julia", "Spark": "Apache Spark",
	"Spring": "Spring Boot", "Flask": "Flask", "Express": "Express", "Chef": "Chef", "Puppet": "Puppet", "Helm": "Helm", "Vault": "HashiCorp Vault", "Consul": "Consul", "Nomad": "Nomad",
	"Excel": "Microsoft Excel", "Unity": "Unity", "Sentinel": "Microsoft Sentinel", "Presto": "Presto", "Beam": "Apache Beam", "Segment": "Segment", "Ray": "Ray", "Argo": "ArgoCD", "Falco": "Falco", "Cypress": "Cypress", "Playwright": "Playwright", "Selenium": "Selenium",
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
	studyFields   = map[string]bool{"Statistics": true, "Machine learning": true, "Computer vision": true, "Cryptography": true, "NLP": true}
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
		study := degreeWord.MatchString(sentence)
		for _, name := range skillsIn(sentence) {
			if _, found := into[name]; !found && !(study && studyFields[name]) {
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
