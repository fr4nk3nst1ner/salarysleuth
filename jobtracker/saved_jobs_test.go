package main

import (
	"strings"
	"testing"
)

func TestApplicationTracking(t *testing.T) {
	publicFixture(t)
	member := signedIn("public", "192.0.2.1")
	call := func(method, body string) (int, map[string]interface{}) {
		code, reply := member.call(requireAuth(handleSavedJobs), method, "/api/saved", body)
		return code, reply
	}
	if code, reply := call("POST", `{"job_id":"one","title":"Tester","stage":"boss","stage_at":"2020-01-01T00:00:00Z"}`); code != 200 {
		t.Fatal(code, reply)
	}
	job := func() SavedJob {
		jobs, err := readSavedJobs("public")
		if err != nil || len(jobs) != 1 {
			t.Fatal(jobs, err)
		}
		return jobs[0]
	}
	if got := job(); got.Stage != "" || got.StageAt != nil {
		t.Fatalf("saving set a stage: %+v", got)
	}
	if code, reply := call("PATCH", `{"job_id":"one","stage":"applied"}`); code != 200 || job().Stage != "applied" || job().StageAt == nil {
		t.Fatal(code, reply)
	}
	since := *job().StageAt
	long := strings.Repeat("é", maxSavedNote+5)
	if code, reply := call("PATCH", `{"job_id":"one","note":"`+long+`"}`); code != 200 {
		t.Fatal(code, reply)
	}
	if got := job(); got.Stage != "applied" || !got.StageAt.Equal(since) || len([]rune(got.Note)) != maxSavedNote {
		t.Fatalf("a note changed the stage or was not shortened: %s %v %d", got.Stage, got.StageAt, len([]rune(got.Note)))
	}
	if code, _ := call("PATCH", `{"job_id":"one","stage":"boss"}`); code != 400 || job().Stage != "applied" {
		t.Fatal("an unknown stage was kept", code)
	}
	if code, _ := call("PATCH", `{"job_id":"two","stage":"applied"}`); code != 404 {
		t.Fatal("changed a job that isn't saved", code)
	}
	if code, _ := call("PATCH", `{"job_id":"one","stage":""}`); code != 200 || job().Stage != "" || job().StageAt != nil || job().Note == "" {
		t.Fatal("going back to saved lost the note or kept the date", code)
	}
	if code, _ := member.call(requireAuth(handleSavedJobs), "PATCH", "/api/saved", `{`); code != 400 {
		t.Fatal(code)
	}
}
