package main

import (
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func storageFixture(t *testing.T) (oldResults string) {
	t.Helper()
	phase1Data(t)
	seedWorkflowUsers(t)
	ensureHistoryDir()
	ensureSavedJobsDir()
	if _, err := addSavedJob("alice", SavedJob{JobID: "kept", Title: "Synthetic", Note: "my note"}); err != nil {
		t.Fatal(err)
	}
	oldResults = saveSearchResults("old", []string{"synthetic"})
	newResults := saveSearchResults("new", []string{"synthetic"})
	hist := &UserHistory{Username: "alice", Entries: []SearchHistoryEntry{
		{ID: "old", Timestamp: time.Now().AddDate(0, 0, -historyRetentionDays-1), Type: "custom_search", ResultsFile: oldResults},
		{ID: "new", Timestamp: time.Now(), Type: "custom_search", ResultsFile: newResults},
	}}
	if err := saveUserHistoryUnsafe(hist); err != nil {
		t.Fatal(err)
	}
	if err := saveUserHistoryUnsafe(&UserHistory{Username: "bob", Entries: []SearchHistoryEntry{{ID: "bob", Timestamp: time.Now(), Type: "filter"}}}); err != nil {
		t.Fatal(err)
	}
	return oldResults
}

func storedResult(name string) bool {
	_, err := os.Stat(filepath.Join(searchResultsDir(), name))
	return err == nil
}

var privateDataRequests = []struct {
	name, method, body string
	handler            http.HandlerFunc
}{
	{"list saved", "GET", "", handleSavedJobs},
	{"saved change", "PATCH", `{"job_id":"kept","stage":"applied"}`, handleSavedJobs},
	{"save", "POST", `{"job_id":"another"}`, handleSavedJobs},
	{"unsave", "DELETE", `{"job_id":"kept"}`, handleSavedJobs},
	{"list history", "GET", "", handleHistory},
	{"add history", "POST", `{"type":"filter"}`, handleHistory},
	{"clear history", "POST", "", handleClearHistory},
}

func TestStorageDamagedPrivateFilesAreKeptAndReported(t *testing.T) {
	for _, damaged := range []string{"", "{broken", `{"jobs":[{"job_id":"kept"`, "null", "{}", "[]", `{"jobs":"bad","entries":"bad"}`} {
		t.Run(damaged, func(t *testing.T) {
			old := storageFixture(t)
			for _, file := range []string{userSavedJobsFile("alice"), userHistoryFile("alice")} {
				if err := os.WriteFile(file, []byte(damaged), 0600); err != nil {
					t.Fatal(err)
				}
			}
			for _, request := range privateDataRequests {
				r := searchRequest(request.handler, request.method, "/synthetic", "alice", request.body)
				if r.Code != 500 || !strings.Contains(r.Body.String(), "damaged and was left unchanged") {
					t.Errorf("%s: %d %s", request.name, r.Code, r.Body.String())
				}
			}
			if r := searchRequest(handleAdminHistory, "GET", "/synthetic", "admin", ""); r.Code != 200 || !strings.Contains(r.Body.String(), `"alice":null`) || !strings.Contains(r.Body.String(), `"bob":[{`) {
				t.Errorf("admin history must flag alice and still list bob: %d %s", r.Code, r.Body.String())
			}
			pruneAllHistory() // The 6-hourly cleanup must not overwrite it either.
			for _, file := range []string{userSavedJobsFile("alice"), userHistoryFile("alice")} {
				if got, _ := os.ReadFile(file); string(got) != damaged {
					t.Errorf("%s was overwritten: %s", filepath.Base(file), got)
				}
			}
			if !storedResult(old) || !storedResult("new.json") {
				t.Error("stored results deleted although history could not be read")
			}
		})
	}
}

func TestStorageUnreadableFileIsNotTreatedAsEmpty(t *testing.T) {
	storageFixture(t)
	for _, file := range []string{userSavedJobsFile("alice"), userHistoryFile("alice")} {
		os.Remove(file)
		if err := os.Mkdir(file, 0700); err != nil { // Reading a directory fails for any user, root included.
			t.Fatal(err)
		}
	}
	for _, request := range privateDataRequests {
		if r := searchRequest(request.handler, request.method, "/synthetic", "alice", request.body); r.Code != 500 {
			t.Errorf("%s: %d %s", request.name, r.Code, r.Body.String())
		}
	}
}

func TestStorageFailedSaveChangesNothing(t *testing.T) {
	old := storageFixture(t)
	savedBefore, _ := os.ReadFile(userSavedJobsFile("alice"))
	historyBefore, _ := os.ReadFile(userHistoryFile("alice"))
	previous := storeRename
	t.Cleanup(func() { storeRename = previous })
	storeRename = func(string, string) error { return errors.New("synthetic full disk") }
	for _, request := range privateDataRequests {
		r := searchRequest(request.handler, request.method, "/synthetic", "alice", request.body)
		if want := map[bool]int{true: 200, false: 500}[request.method == "GET"]; r.Code != want {
			t.Errorf("%s: %d %s, want %d", request.name, r.Code, r.Body.String(), want)
		}
	}
	pruneAllHistory()
	savedAfter, _ := os.ReadFile(userSavedJobsFile("alice"))
	historyAfter, _ := os.ReadFile(userHistoryFile("alice"))
	if string(savedAfter) != string(savedBefore) || string(historyAfter) != string(historyBefore) {
		t.Error("failed save changed stored data")
	}
	if !storedResult(old) || !storedResult("new.json") {
		t.Error("failed save deleted results that history still lists")
	}
	filepath.Walk(config.DataDir, func(path string, _ os.FileInfo, _ error) error {
		if strings.Contains(path, ".store-") {
			t.Errorf("temporary file left behind: %s", path)
		}
		return nil
	})
}

func TestStorageHealthyFilesStillWork(t *testing.T) {
	old := storageFixture(t)
	pruneAllHistory()
	if storedResult(old) || !storedResult("new.json") || len(loadUserHistory("alice").Entries) != 1 {
		t.Error("cleanup did not remove exactly the expired entry and its results")
	}
	if r := searchRequest(handleHistoryResults, "GET", "/api/history/results/new", "alice", ""); r.Code != 200 || !json.Valid(r.Body.Bytes()) {
		t.Errorf("stored results: %d %s", r.Code, r.Body.String())
	}
	if err := os.WriteFile(filepath.Join(searchResultsDir(), "new.json"), []byte("[brok"), 0600); err != nil {
		t.Fatal(err)
	}
	if r := searchRequest(handleHistoryResults, "GET", "/api/history/results/new", "alice", ""); r.Code != 500 {
		t.Errorf("damaged results reported as %d", r.Code)
	}
	if r := searchRequest(handleClearHistory, "POST", "/synthetic", "alice", ""); r.Code != 200 || storedResult("new.json") {
		t.Errorf("clear history: %d, results kept: %v", r.Code, storedResult("new.json"))
	}
	if r := searchRequest(handleSavedJobs, "DELETE", "/synthetic", "alice", `{"job_id":"kept"}`); r.Code != 200 || len(getUserSavedJobsList("alice")) != 0 {
		t.Errorf("unsave: %d %s", r.Code, r.Body.String())
	}
	// A user with no files yet simply has none, and an old null list is valid.
	if len(getUserSavedJobsList("carol")) != 0 || len(getUserHistory("carol")) != 0 {
		t.Error("new user should start empty")
	}
	os.WriteFile(userSavedJobsFile("alice"), []byte(`{"username":"alice","jobs":null}`), 0600)
	if r := searchRequest(handleSavedJobs, "POST", "/synthetic", "alice", `{"job_id":"first"}`); r.Code != 200 || len(getUserSavedJobsList("alice")) != 1 {
		t.Errorf("save to an old empty file: %d %s", r.Code, r.Body.String())
	}
}

func TestStorageInvitationsReportFailures(t *testing.T) {
	storageFixture(t)
	if err := saveTokensUnsafe(&TokenStoreData{Tokens: map[string]RegistrationToken{"one": {Token: "one", Role: "user", ExpiresAt: time.Now().Add(time.Hour)}}}); err != nil {
		t.Fatal(err)
	}
	register := `{"username":"newuser","password":"synthetic-password","token":"one"}`
	previous := storeRename
	t.Cleanup(func() { storeRename = previous })
	storeRename = func(string, string) error { return errors.New("synthetic full disk") }
	for method, body := range map[string]string{"POST": `{"role":"user"}`, "DELETE": `{"token":"one"}`} {
		if r := searchRequest(handleAdminTokens, method, "/synthetic", "alice", body); r.Code != 500 || strings.Contains(r.Body.String(), `"token"`) {
			t.Errorf("%s with failed save: %d %s", method, r.Code, r.Body.String())
		}
	}
	storeRename = previous
	os.WriteFile(tokenStoreFile(), []byte("{broken"), 0600)
	for method, body := range map[string]string{"GET": "", "POST": `{"role":"user"}`, "DELETE": `{"token":"one"}`} {
		if r := searchRequest(handleAdminTokens, method, "/synthetic", "alice", body); r.Code != 500 {
			t.Errorf("%s with damaged file: %d %s", method, r.Code, r.Body.String())
		}
	}
	if r := searchRequest(handleRegister, "POST", "/synthetic", "", register); r.Code != 500 {
		t.Errorf("registration with damaged invitations: %d %s", r.Code, r.Body.String())
	}
	if got, _ := os.ReadFile(tokenStoreFile()); string(got) != "{broken" {
		t.Error("damaged invitations overwritten")
	}
}

func TestStoragePageReportsFailures(t *testing.T) {
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("Node is needed to execute the shipped page code")
	}
	if output, err := exec.Command(node, "testdata/storage-ui.cjs").CombinedOutput(); err != nil {
		t.Fatalf("page code: %v\n%s", err, output)
	}
}

// Open mode has no users.json until the first invited person registers.
func TestStorageFirstRegistrationCreatesAccounts(t *testing.T) {
	phase1Data(t)
	t.Setenv("WEB_OPEN_MODE", "true")
	if err := saveTokensUnsafe(&TokenStoreData{Tokens: map[string]RegistrationToken{"one": {Token: "one", Role: "admin", ExpiresAt: time.Now().Add(time.Hour)}}}); err != nil {
		t.Fatal(err)
	}
	r := searchRequest(handleRegister, "POST", "/synthetic", "", `{"username":"newuser","password":"synthetic-password","token":"one"}`)
	if r.Code != 200 || loadUsers().Users["newuser"].Role != "admin" {
		t.Fatalf("first registration: %d %s", r.Code, r.Body.String())
	}
}

func TestStorageWriteKeepsSymlinkAndRestrictsMode(t *testing.T) {
	dir := t.TempDir()
	real, link := filepath.Join(dir, "real.json"), filepath.Join(dir, "link.json")
	if err := os.WriteFile(real, []byte("{}"), 0644); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(real, link); err != nil {
		t.Skip("symlinks unavailable")
	}
	if err := writeStore(link, []byte("new")); err != nil {
		t.Fatal(err)
	}
	info, _ := os.Lstat(link)
	target, _ := os.Stat(real)
	got, _ := os.ReadFile(real)
	if info.Mode()&os.ModeSymlink == 0 || string(got) != "new" || target.Mode().Perm() != 0600 {
		t.Fatalf("link kept=%v content=%q mode=%v", info.Mode()&os.ModeSymlink != 0, got, target.Mode().Perm())
	}
	os.Remove(real)
	if _, err := readStore(link, "jobs", &UserSavedJobs{}); err == nil {
		t.Error("broken link read as an empty store")
	}
	if err := writeStore(link, []byte("new")); err == nil {
		t.Error("broken link replaced with a new file")
	}
}
