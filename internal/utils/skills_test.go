package utils

import (
	"compress/gzip"
	"io"
	"os"
	"reflect"
	"strings"
	"testing"
	"time"
)

func TestSkillsIn(t *testing.T) {
	for line, want := range map[string]string{
		"Proficiency in Go, Rust or C/C++":                          "Go Rust C C++",
		"Experience with Golang":                                    "Go",
		"Go above and beyond for customers":                         "",
		"Go-to-market work with R&D":                                "Go-to-market",
		"Strong Python; R is a plus":                                "Python R",
		"Vitamin C and a spark of joy":                              "",
		"Be a swift learner, express ideas":                         "",
		"Programming in Swift":                                      "Swift",
		"Experience with Puppet, Chef or Ansible":                   "Puppet Chef Ansible",
		"Our chef cooks lunch":                                      "",
		"Knowledge of C, C++ and R":                                 "C C++ R",
		"Java and JavaScript":                                       "Java JavaScript",
		"C#, .NET and ASP.NET Core":                                 "C# .NET ASP.NET",
		"Node.js, Next.js, and Vue.js.":                             "Node.js Next.js Vue",
		"CI/CD, k8s and Postgres":                                   "CI/CD Kubernetes PostgreSQL",
		"Red-team work and pen testing":                             "Red teaming Penetration testing",
		"Knowledge of MITRE ATT&CK, SOC 2 and ISO 27001":            "MITRE ATT&CK SOC 2 ISO 27001",
		"Spring, Boot camp graduates":                               "",
		"Microsoft Office tools, including Word, Excel, PowerPoint": "",
		"SQL and Excel":                                             "SQL Microsoft Excel",
		"Apache Spark or PySpark":                                   "Apache Spark Apache Spark",
	} {
		if got := strings.Join(skillsIn(line), " "); got != want {
			t.Errorf("%q: %q, want %q", line, got, want)
		}
	}
}

// One posting must not hold up a scan.
func TestSkillsInLongLine(t *testing.T) {
	started := time.Now()
	ReadDetails("Requirements:\n- " + strings.Repeat("Go, ", 1<<17))
	if took := time.Since(started); took > 10*time.Second {
		t.Errorf("took %v", took)
	}
}

func TestSkillsByPart(t *testing.T) {
	read := func(text string) []string {
		if details := ReadDetails(text); details != nil {
			return details.Skills
		}
		return nil
	}
	page := `<p>Acme makes Kubernetes tools and has experience with Terraform customers.</p>
<h3>What you'll do</h3><ul><li>Run our Kafka clusters</li></ul>
<h3>Requirements</h3><ul><li>BS in Statistics or experience with Python</li><li>Go required. Rust is a plus</li></ul>
<h3>Nice to have</h3><ul><li>AWS, e.g. EKS</li><li>Python</li></ul>
<p>Okta is an equal opportunity employer with experience in many fields and welcomes everyone to its team, whoever they are.</p>`
	if got, want := read(page), []string{"Python", "Go", "Rust", "AWS"}; !reflect.DeepEqual(got, want) {
		t.Errorf("%q, want %q", got, want)
	}
	// Without such parts, what the text asks for counts.
	if got := read("We build Snowflake apps.\nYou have experience with Python and Django."); !reflect.DeepEqual(got, []string{"Python", "Django"}) {
		t.Errorf("%q", got)
	}
	many := read("Requirements:\n- Python, Java, Kotlin, Scala, PHP, Perl, Haskell, Elixir, Erlang, Clojure, MATLAB, Lua, Solidity, VHDL")
	if len(many) != maxSkills || many[0] != "Python" {
		t.Errorf("%q", many)
	}
	for _, name := range skillsByWords {
		if strings.Contains(name, ",") { // The filter separates skills with commas.
			t.Errorf("comma in %q", name)
		}
	}
}

func TestKeepDescriptions(t *testing.T) {
	text := "<p>Hello</p><ul><li>5+ years of experience</li></ul>"
	if ReadDetails(text).Text != "" {
		t.Error("kept without being asked")
	}
	DescriptionFolder = t.TempDir()
	defer func() { DescriptionFolder = "" }()
	hash := ReadDetails(text).Text
	path := DescriptionFile(DescriptionFolder, hash)
	file, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	unzipped, err := gzip.NewReader(file)
	if err != nil {
		t.Fatal(err)
	}
	if got, _ := io.ReadAll(unzipped); string(got) != "Hello\n• 5+ years of experience\n" {
		t.Errorf("kept %q", got)
	}
	old := time.Now().Add(-time.Hour * 1000)
	os.Chtimes(path, old, old)
	if ReadDetails(text).Text != hash || ReadDetails(text+"x").Text == hash {
		t.Error("the hash doesn't follow the text")
	}
	if info, _ := os.Stat(path); time.Since(info.ModTime()) > time.Hour {
		t.Error("reading the text again did not renew it")
	}
	// A full or read-only disk must not stop a scan.
	DescriptionFolder = path
	if details := ReadDetails(text); details == nil || details.Years != 5 || details.Text != "" {
		t.Errorf("%+v", details)
	}
}
