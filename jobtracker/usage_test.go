package main

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestUsageCountsOnlyDailyTotals(t *testing.T) {
	publicFixture(t)
	siteUsage = usageCounter{}
	t.Cleanup(func() { siteUsage = usageCounter{} })
	send := func(body string, headers ...string) {
		t.Helper()
		r := httptest.NewRequest(http.MethodPost, "/api/count", strings.NewReader(body))
		r.Host = "jobs.test:8443"
		r.Header.Set("X-Real-Ip", "203.0.113.9")
		for i := 0; i < len(headers); i += 2 {
			r.Header.Set(headers[i], headers[i+1])
		}
		w := httptest.NewRecorder()
		handleCount(w, r)
		if w.Code != http.StatusNoContent || len(w.Result().Cookies()) != 0 {
			t.Errorf("%s: %d", body, w.Code)
		}
	}
	send(`{"what":"visits","from":"www.google.co.uk"}`)
	send(`{"what":"visits","from":"someone.example"}`)
	send(`{"what":"visits","from":"jobs.test"}`)
	send(`{"what":"visits"}`)
	send(`{"what":"opened","from":"ignored.example"}`)
	for _, ignored := range []string{`{"what":"signups"}`, `{"what":"anything"}`, `broken`} {
		send(ignored)
	}
	send(`{"what":"visits"}`, "User-Agent", "Googlebot/2.1")
	send(`{"what":"visits"}`, "Sec-Fetch-Site", "cross-site")

	now := time.Now()
	day := now.Format(time.DateOnly)
	check := func(when string, visits int) {
		t.Helper()
		totals, err := siteUsage.totals()
		got := totals.Days[day]
		if err != nil || got.Counts[countVisits] != visits || got.Counts[countOpened] != 1 || len(got.Counts) != 2 || got.From["google"] != 1 || got.From["other"] != 1 {
			t.Errorf("%s: %v %v", when, got, err)
		}
	}
	check("before saving", 4)
	os.Mkdir(usageFile(), 0700)
	if siteUsage.save(now) == nil {
		t.Error("saved over a folder")
	}
	os.Remove(usageFile())
	if err := siteUsage.save(now); err != nil {
		t.Fatal(err)
	}
	check("after a failed try and a save", 4)
	send(`{"what":"visits"}`)
	if err := siteUsage.save(now); err != nil {
		t.Fatal(err)
	}
	check("added to the file", 5)
	data, _ := os.ReadFile(usageFile())
	for _, private := range []string{"203.0.113", "example", "jobs.test"} {
		if strings.Contains(string(data), private) {
			t.Errorf("%s was kept: %s", private, data)
		}
	}
	if err := checkData(map[string][]byte{"usage.json": []byte("{")}); err == nil {
		t.Error("a damaged file passed the backup check")
	}

	for range 200 {
		send(`{"what":"opened"}`)
	}
	if totals, _ := siteUsage.totals(); totals.Days[day].Counts[countOpened] > 120 {
		t.Error("one address can count without limit")
	}
	siteUsage.count(now.AddDate(-3, 0, 0), countVisits, "")
	siteUsage.save(now)
	if totals, _ := siteUsage.totals(); len(totals.Days) != 1 {
		t.Error("old days are kept")
	}
}

func TestAdminsAreNotCounted(t *testing.T) {
	siteUsage = usageCounter{}
	t.Cleanup(func() { siteUsage = usageCounter{} })
	r := httptest.NewRequest(http.MethodPost, "/", nil)
	countUse(r, User{Role: "admin"}, countSearches, "")
	if len(siteUsage.pending.Days) != 0 {
		t.Error("an admin was counted")
	}
	countUse(r, User{Role: guestRole}, countSearches, "")
	if len(siteUsage.pending.Days) != 1 {
		t.Error("a guest was not counted")
	}
}

func TestCameFrom(t *testing.T) {
	for host, want := range map[string]string{
		"www.google.com": "google", "google.com.au": "google", "search.brave.com": "brave", "duckduckgo.com": "duckduckgo", "uk.search.yahoo.com": "yahoo",
		"notgoogle.com": "other", "mail.google.com": "other", "docs.google.com": "other", "mail.yahoo.com": "other", "google.com.evil.test": "other", "linkedin.com": "other", "": "direct", "Jobs.hacks.xxx": "",
	} {
		if got := cameFrom(host, "jobs.hacks.xxx"); got != want {
			t.Errorf("%s: %q, want %q", host, got, want)
		}
	}
}

func TestRestoreKeepsUsage(t *testing.T) {
	root, staging := t.TempDir(), t.TempDir()
	write := func(folder, text string) {
		t.Helper()
		if err := writeStore(filepath.Join(folder, "usage.json"), []byte(text)); err != nil {
			t.Fatal(err)
		}
	}
	keep := func(want string) {
		t.Helper()
		if err := keepUsage(root, staging); err != nil {
			t.Fatal(err)
		}
		if data, _ := os.ReadFile(filepath.Join(staging, "usage.json")); string(data) != want {
			t.Errorf("got %s, want %s", data, want)
		}
	}
	write(staging, `{"days":{"2026-12-01":{"counts":{"visits":3}},"2026-12-02":{"counts":{"visits":1}}}}`)
	write(root, `{"days":{"2026-12-02":{"counts":{"visits":4,"saved":1}},"2026-12-03":{"counts":{"visits":5}}}}`)
	merged := `{"days":{"2026-12-01":{"counts":{"visits":3}},"2026-12-02":{"counts":{"saved":1,"visits":4}},"2026-12-03":{"counts":{"visits":5}}}}`
	keep(merged)
	write(root, "damaged")
	keep(merged)
	// The live file was moved away when a restore was cut off.
	os.Remove(filepath.Join(root, "usage.json"))
	os.Remove(filepath.Join(staging, "usage.json"))
	write(filepath.Join(root, replacedPrefix+"1"), merged)
	keep("")
	writeStore(filepath.Join(root, restoreMarker), []byte("x"))
	keep(merged)
}
