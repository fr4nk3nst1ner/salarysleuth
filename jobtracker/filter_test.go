package main

import (
	"os"
	"testing"

	"gopkg.in/yaml.v3"
)

func TestMainListKeepsSecurityJobsOnly(t *testing.T) {
	data, err := os.ReadFile("config.yaml")
	if err != nil {
		t.Fatal(err)
	}
	var shipped AppConfig
	if err := yaml.Unmarshal(data, &shipped); err != nil {
		t.Fatal(err)
	}
	old := appConfig
	t.Cleanup(func() { appConfig = old })
	for name, cfg := range map[string]*AppConfig{"config.yaml": &shipped, "built-in": getDefaultConfig()} {
		appConfig = cfg
		for title, want := range map[string]bool{
			"Security Engineer, Threat Intelligence":       true,
			"Software Engineer, Infrastructure Security":   true,
			"Senior Security Engineer - Incident Response": true,
			"Senior Technical Program Manager - Security":  true,
			"Security Compliance Analyst":                  true,
			"Chief Information Security Officer":           true,
			"OT Security Engineer, Physical Security":      true,
			"Red Teamer":                                  true,
			"Cybersecurity Analyst":                       true,
			"Technical Recruiter, Security":               false,
			"Enterprise Security Sales Specialist":        false,
			"Privacy & Security Counsel":                  false,
			"Federal Account Director, National Security": false,
			"Security Officer 3":                          false,
			"Software Engineer, Payments":                 false,
			"Risk and Compliance Manager":                 false,
		} {
			if got := len(filterSecurityJobs([]Job{{Title: title}})) == 1; got != want {
				t.Errorf("%s: %q kept %v, want %v", name, title, got, want)
			}
		}
	}
}
