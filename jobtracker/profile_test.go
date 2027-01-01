package main

import (
	"fmt"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"
)

func TestJobFit(t *testing.T) {
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node is not installed")
	}
	for _, script := range []string{"profile-ui", "insights-ui", "tailor-ui", "changes-ui"} {
		if output, err := exec.Command(node, "testdata/"+script+".cjs").CombinedOutput(); err != nil {
			t.Errorf("%s: %v\n%s", script, err, output)
		}
	}
}

func TestProfile(t *testing.T) {
	publicFixture(t)
	member := signedIn("public", "192.0.2.1")
	call := func(who *visitor, method, body string) (int, map[string]interface{}) {
		return who.call(requireAuth(handleProfile), method, "/api/profile", body)
	}
	if code, reply := call(member, "GET", ""); code != 200 || reply["profile"] != nil {
		t.Fatal(code, reply)
	}
	if code, _ := call(&visitor{address: "192.0.2.3"}, "GET", ""); code != 401 {
		t.Error("read without signing in", code)
	}
	for _, bad := range []string{`null`, `{`, `{"years":-1}`, `{"years":61}`, `{"pay":-5}`, `{"clearance":"boss"}`, `{"permission":"x"}`} {
		if code, _ := call(member, "PUT", bad); code != 400 {
			t.Errorf("%s gave %d", bad, code)
		}
	}
	skills := strings.Repeat(`"x",`, 5)
	for i := range 80 {
		skills += fmt.Sprintf(`"skill %d",`, i)
	}
	body := `{"years":0,"skills":[` + skills + `"` + strings.Repeat("é", 500) + `"],"places":["Austin,  TX","austin, tx",""],"clearance":"none","permission":"visa","pay":150000}`
	code, reply := call(member, "PUT", body)
	profile, _ := reply["profile"].(map[string]interface{})
	if code != 200 || profile["years"] != 0.0 || len(profile["skills"].([]interface{})) != maxProfileSkills || fmt.Sprint(profile["places"]) != "[Austin, TX]" {
		t.Fatal(code, reply)
	}
	if code, reply := call(signedIn("invited", "192.0.2.2"), "GET", ""); code != 200 || reply["profile"] != nil {
		t.Error("someone else's profile", code, reply)
	}
	if data, _ := os.ReadFile(userProfileFile("public")); checkData(map[string][]byte{"profiles/public.json": data}) != nil || checkData(map[string][]byte{"profiles/public.json": []byte("{")}) == nil {
		t.Error("backups don't check profiles")
	}
	// A new account with the old name starts empty.
	writeUsers(t, User{Username: "public", PasswordHash: "x", Role: "user", CreatedAt: time.Now().Add(time.Hour)})
	if code, reply := call(signedIn("public", "192.0.2.1"), "GET", ""); code != 200 || reply["profile"] != nil {
		t.Error("kept by name", code, reply)
	}
	member = signedIn("public", "192.0.2.1")
	if code, _ := call(member, "PUT", `{"years":3}`); code != 200 {
		t.Fatal(code)
	}
	for range 2 {
		if code, reply := call(member, "DELETE", ""); code != 200 || reply["profile"] != nil {
			t.Error(code, reply)
		}
	}
	if _, err := os.Stat(userProfileFile("public")); !os.IsNotExist(err) {
		t.Error("the file is still there", err)
	}
}
