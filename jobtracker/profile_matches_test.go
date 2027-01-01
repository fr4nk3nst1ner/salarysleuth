package main

import (
	"fmt"
	"os"
	"strings"
	"testing"
	"time"
)

func TestProfileMatches(t *testing.T) {
	publicFixture(t)
	member := signedIn("public", "192.0.2.1")
	profile := func(method, body string) (int, map[string]interface{}) {
		return member.call(requireAuth(handleProfile), method, "/api/profile", body)
	}
	post := func(who *visitor, body string) (int, string) {
		code, reply := who.call(requireAuth(handleProfileMatches), "POST", "/api/profile/matches", body)
		return code, fmt.Sprint(reply["matches"])
	}
	day := func(offset, strong int) string {
		return fmt.Sprintf(`{"day":%q,"strong":%d,"compared":100,"rule":2}`, time.Now().UTC().AddDate(0, 0, offset).Format(time.DateOnly), strong)
	}
	if code, _ := post(member, day(0, 5)); code != 404 {
		t.Error("counted without a profile", code)
	}
	if code, _ := profile("PUT", `{"years":3}`); code != 200 {
		t.Fatal(code)
	}
	if code, _ := post(&visitor{address: "192.0.2.3"}, day(0, 5)); code != 401 {
		t.Error("signed out", code)
	}
	for _, bad := range []string{`{`, `{}`, day(-5, 1), day(5, 1), day(0, -1), day(0, 101), strings.Replace(day(0, 1), "100", "9999999", 1), `{"day":"x","strong":1,"compared":2}`, `{"x":"` + strings.Repeat("y", 2000) + `"}`} {
		if code, _ := post(member, bad); code != 400 {
			t.Errorf("%.60s gave %d", bad, code)
		}
	}
	post(member, day(-1, 5))
	if _, got := post(member, day(-1, 6)); strings.Count(got, "day:") != 1 || !strings.Contains(got, "strong:6") || strings.Contains(got, "changed") {
		t.Error("one count a day, the latest:", got)
	}
	// Saving the same details again changes nothing; other details do.
	profile("PUT", `{"years":3}`)
	if _, got := post(member, day(0, 7)); strings.Count(got, "day:") != 2 || strings.Contains(got, "changed") {
		t.Error("same details:", got)
	}
	if code, reply := profile("PUT", `{"years":4}`); code != 200 || strings.Count(fmt.Sprint(reply["matches"]), "day:") != 2 {
		t.Error("saving lost the counts", code, reply)
	}
	post(member, day(0, 9))
	if _, got := post(member, day(0, 10)); strings.Count(got, "changed:true") != 1 || !strings.Contains(got, "strong:10") {
		t.Error("other details:", got)
	}
	if _, got := post(member, day(-1, 50)); strings.Contains(got, "strong:50") {
		t.Error("an earlier day replaced a later one:", got)
	}
	if _, reply := signedIn("invited", "192.0.2.2").call(requireAuth(handleProfile), "GET", "/api/profile", ""); reply["matches"] != nil {
		t.Error("someone else's counts", reply)
	}
	profile("DELETE", "")
	if _, err := os.Stat(userProfileFile("public")); !os.IsNotExist(err) {
		t.Error("the counts outlive the profile", err)
	}
	if _, reply := profile("PUT", `{"years":4}`); reply["matches"] != nil {
		t.Error("counts came back", reply)
	}
}

func TestMatchDaysAreLimited(t *testing.T) {
	var stored storedProfile
	start := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	for i := range maxMatchDays + 20 {
		stored.add(matchDay{Day: start.AddDate(0, 0, i).Format(time.DateOnly), Rule: 1 + i/380})
	}
	if last := stored.Matches[len(stored.Matches)-1]; len(stored.Matches) != maxMatchDays || stored.Matches[0].Day != "2026-01-21" || last.Changed || !stored.Matches[len(stored.Matches)-5].Changed {
		t.Error(len(stored.Matches), stored.Matches[0], last)
	}
}
