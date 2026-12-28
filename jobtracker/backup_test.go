package main

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"
)

var backupTime = time.Date(2026, 12, 28, 9, 0, 0, 0, time.Local)

// backupFixture fills every kind of file the tracker stores.
func backupFixture(t *testing.T) string {
	t.Helper()
	storageFixture(t)
	for name, content := range map[string]string{
		"jobs.json":         `{"jobs":[{"id":"job"}]}`,
		"tokens.json":       `{"tokens":{}}`,
		"last_refresh.json": `{"status":"success"}`,
		"alice.json.bad":    `{moved aside`,
		"cron.log":          `log`,
		".store-123":        `partial`,
	} {
		if err := os.WriteFile(filepath.Join(config.DataDir, name), []byte(content), 0600); err != nil {
			t.Fatal(err)
		}
	}
	// A valid username that looks like a folder set aside by a restore.
	if err := saveUserSavedJobsUnsafe(&UserSavedJobs{Username: replacedPrefix + "bob", Jobs: []SavedJob{{JobID: "bob"}}}); err != nil {
		t.Fatal(err)
	}
	ensureAlertsDir()
	if err := saveUserAlerts("alice", UserAlertConfig{Schedules: []ScheduledScan{{ID: "one"}}}); err != nil {
		t.Fatal(err)
	}
	return filepath.Join(t.TempDir(), "backups")
}

func snapshot(t *testing.T) map[string][]byte {
	t.Helper()
	files, err := collectData(config.DataDir)
	if err != nil {
		t.Fatal(err)
	}
	return files
}

func sameFiles(a, b map[string][]byte) bool {
	if len(a) != len(b) {
		return false
	}
	for name, data := range a {
		if other, ok := b[name]; !ok || !bytes.Equal(data, other) {
			return false
		}
	}
	return true
}

func TestBackupRestoresEverything(t *testing.T) {
	folder := backupFixture(t)
	before := snapshot(t)
	file, _, err := createBackup(folder, backupTime)
	if err != nil {
		t.Fatal(err)
	}
	if info, _ := os.Stat(file); info.Mode().Perm() != 0600 {
		t.Errorf("backup mode %v", info.Mode().Perm())
	}
	if len(before) != 12 || before["saved_jobs/"+replacedPrefix+"bob.json"] == nil || before["cron.log"] != nil || before[".store-123"] != nil || before["alice.json.bad"] == nil {
		t.Errorf("unexpected backup contents: %d files", len(before))
	}
	// Later changes, a deletion and damage must all be undone by the restore.
	if _, err := addSavedJob("alice", SavedJob{JobID: "later"}); err != nil {
		t.Fatal(err)
	}
	os.Remove(filepath.Join(config.DataDir, "tokens.json"))
	os.WriteFile(userHistoryFile("alice"), []byte("{broken"), 0600)
	os.WriteFile(userSavedJobsFile("newer"), []byte(`{"jobs":[]}`), 0600)
	changed := snapshot(t)

	replaced, _, err := restoreBackup(file, backupTime)
	if err != nil {
		t.Fatal(err)
	}
	if !sameFiles(before, snapshot(t)) {
		t.Error("restored data differs from the backup")
	}
	kept, err := collectData(replaced)
	if err != nil || !sameFiles(changed, kept) {
		t.Errorf("previous data was not kept: %v", err)
	}
	if _, err := os.Stat(filepath.Join(config.DataDir, "cron.log")); err != nil {
		t.Error("log moved by restore")
	}
	for _, name := range []string{restoreMarker, restoreStaging} {
		if _, err := os.Lstat(filepath.Join(config.DataDir, name)); !os.IsNotExist(err) {
			t.Errorf("%s left behind", name)
		}
	}
	if len(getUserSavedJobsList("alice")) != 1 || authenticationMode() != "login" {
		t.Error("tracker cannot use the restored data")
	}
	// The set-aside copy must not leak into the next backup.
	if _, files, err := createBackup(folder, backupTime.Add(time.Second)); err != nil || !sameFiles(before, files) {
		t.Errorf("backup after restore: %v", err)
	}
}

func TestBackupRestoresIntoNewInstallation(t *testing.T) {
	file, files, err := createBackup(backupFixture(t), backupTime)
	if err != nil {
		t.Fatal(err)
	}
	config.DataDir = filepath.Join(t.TempDir(), "new", "data")
	replaced, _, err := restoreBackup(file, backupTime)
	if err != nil || replaced != "" || !sameFiles(files, snapshot(t)) {
		t.Fatalf("restore into an empty folder: replaced=%q err=%v", replaced, err)
	}
}

func TestBackupRefusesBadSources(t *testing.T) {
	folder := backupFixture(t)
	for _, name := range []string{"users.json", "tokens.json", "jobs.json", "saved_jobs/alice.json", "history/alice.json", "alerts/alice.json", "search_results/new.json"} {
		file := filepath.Join(config.DataDir, filepath.FromSlash(name))
		good, err := os.ReadFile(file)
		if err != nil {
			t.Fatal(err)
		}
		os.WriteFile(file, []byte("{broken"), 0600)
		if _, _, err := createBackup(folder, backupTime); err == nil || !strings.Contains(err.Error(), name) {
			t.Errorf("damaged %s: %v", name, err)
		}
		os.WriteFile(file, good, 0600)
	}
	for _, inside := range []string{config.DataDir, filepath.Join(config.DataDir, "new", "backups")} {
		if _, _, err := createBackup(inside, backupTime); err == nil {
			t.Errorf("backup inside the data directory allowed: %s", inside)
		}
	}
	if _, err := os.Stat(filepath.Join(config.DataDir, "new")); !os.IsNotExist(err) {
		t.Error("refused backup created a folder")
	}
	if _, err := os.Stat(folder); !os.IsNotExist(err) {
		t.Error("refused backup left files")
	}
	if _, _, err := createBackup(folder, backupTime); err != nil {
		t.Fatal(err)
	}
	if _, _, err := createBackup(folder, backupTime); err == nil {
		t.Error("existing backup overwritten")
	}
	config.DataDir = t.TempDir()
	if _, _, err := createBackup(folder, backupTime.Add(time.Hour)); err == nil {
		t.Error("empty data directory backed up")
	}
}

func makeArchive(t *testing.T, names []string, contents map[string]string, manifest interface{}) string {
	t.Helper()
	file := filepath.Join(t.TempDir(), "made.tar.gz")
	out, err := os.Create(file)
	if err != nil {
		t.Fatal(err)
	}
	defer out.Close()
	compressed := gzip.NewWriter(out)
	archive := tar.NewWriter(compressed)
	listed, _ := json.Marshal(manifest)
	contents[backupManifest] = string(listed)
	for _, name := range append([]string{backupManifest}, names...) {
		archive.WriteHeader(&tar.Header{Name: name, Mode: 0600, Size: int64(len(contents[name]))})
		io.WriteString(archive, contents[name])
	}
	archive.Close()
	compressed.Close()
	return file
}

func TestBackupRejectsDamagedAndHostileArchives(t *testing.T) {
	good, _, err := createBackup(backupFixture(t), backupTime)
	if err != nil {
		t.Fatal(err)
	}
	before := snapshot(t)
	data, _ := os.ReadFile(good)
	flipped := append([]byte(nil), data...)
	flipped[len(flipped)/2] ^= 0xff
	bad := map[string]string{}
	for name, content := range map[string][]byte{"cut short": data[:len(data)/2], "missing last byte": data[:len(data)-1], "changed": flipped, "not an archive": []byte("hello"), "empty": nil} {
		bad[name] = filepath.Join(t.TempDir(), "bad.tar.gz")
		os.WriteFile(bad[name], content, 0600)
	}
	sum := func(s string) string { h := sha256.Sum256([]byte(s)); return hex.EncodeToString(h[:]) }
	users := `{"users":{}}`
	entry := func(name string) backupFile { return backupFile{Path: name, Size: len(users), SHA256: sum(users)} }
	for _, name := range []string{"../escape.json", "/absolute.json", "a/../../escape.json", "a//b.json", restoreMarker, replacedPrefix + "x/users.json", `..\escape.json`} {
		bad["path "+name] = makeArchive(t, []string{"data/" + name}, map[string]string{"data/" + name: users}, backupInfo{Version: 1, Files: []backupFile{entry(name)}})
	}
	bad["unlisted file"] = makeArchive(t, []string{"data/users.json", "data/extra.json"}, map[string]string{"data/users.json": users, "data/extra.json": users}, backupInfo{Version: 1, Files: []backupFile{entry("users.json")}})
	bad["repeated file"] = makeArchive(t, []string{"data/users.json", "data/users.json"}, map[string]string{"data/users.json": users}, backupInfo{Version: 1, Files: []backupFile{entry("users.json")}})
	bad["missing file"] = makeArchive(t, nil, map[string]string{}, backupInfo{Version: 1, Files: []backupFile{entry("users.json")}})
	bad["newer version"] = makeArchive(t, []string{"data/users.json"}, map[string]string{"data/users.json": users}, backupInfo{Version: 2, Files: []backupFile{entry("users.json")}})
	bad["damaged data"] = makeArchive(t, []string{"data/users.json"}, map[string]string{"data/users.json": "{broken"}, backupInfo{Version: 1, Files: []backupFile{{Path: "users.json", Size: 7, SHA256: sum("{broken")}}})
	for name, file := range bad {
		if _, _, err := restoreBackup(file, backupTime); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
	if !sameFiles(before, snapshot(t)) {
		t.Error("a rejected backup changed the data")
	}
	if leftovers, _ := filepath.Glob(filepath.Join(config.DataDir, "*restore*")); len(leftovers) != 0 {
		t.Errorf("left behind: %v", leftovers)
	}
}

func TestRestoreFailureAtEveryStepPutsDataBack(t *testing.T) {
	file, _, err := createBackup(backupFixture(t), backupTime)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := addSavedJob("alice", SavedJob{JobID: "later"}); err != nil {
		t.Fatal(err)
	}
	before := snapshot(t)
	previous := storeRename
	t.Cleanup(func() { storeRename = previous })
	for step := 1; ; step++ {
		calls := 0
		storeRename = func(from, to string) error {
			if calls++; calls == step {
				return errors.New("synthetic failure")
			}
			return os.Rename(from, to)
		}
		_, _, err := restoreBackup(file, backupTime)
		storeRename = previous
		if calls < step {
			if err != nil || step < 15 {
				t.Fatalf("restore did not complete after %d steps: %v", calls, err)
			}
			return
		}
		if err == nil || !sameFiles(before, snapshot(t)) || restoreInterrupted() != nil {
			t.Fatalf("failure at step %d: err=%v interrupted=%v", step, err, restoreInterrupted())
		}
		if leftovers, _ := filepath.Glob(filepath.Join(config.DataDir, replacedPrefix+"*")); len(leftovers) != 0 {
			t.Fatalf("failure at step %d left %v", step, leftovers)
		}
	}
}

// Being killed midway leaves the marker: nothing may start until it is redone.
func TestRestoreKilledMidwayCanBeRepeated(t *testing.T) {
	folder := backupFixture(t)
	file, files, err := createBackup(folder, backupTime)
	if err != nil {
		t.Fatal(err)
	}
	previous := storeRename
	t.Cleanup(func() { storeRename = previous })
	func() {
		defer func() { recover() }()
		storeRename = func(from, to string) error {
			if strings.HasSuffix(to, "saved_jobs") {
				panic("killed")
			}
			return os.Rename(from, to)
		}
		restoreBackup(file, backupTime)
	}()
	storeRename = previous
	if restoreInterrupted() == nil {
		t.Fatal("half-restored data would be used")
	}
	if _, _, err := createBackup(folder, backupTime.Add(time.Hour)); err == nil {
		t.Error("half-restored data was backed up")
	}
	if _, _, err := restoreBackup(file, backupTime.Add(time.Minute)); err != nil {
		t.Fatal(err)
	}
	if restoreInterrupted() != nil || !sameFiles(files, snapshot(t)) {
		t.Error("repeating the restore did not finish it")
	}
	first := filepath.Join(config.DataDir, replacedPrefix+backupTime.Format("20060102-150405"), "jobs.json") // Moved before the simulated kill.
	if _, err := os.Stat(first); err != nil {
		t.Error("data set aside by the interrupted restore was lost")
	}
}

func TestRestoreRefusesWhileTrackerRuns(t *testing.T) {
	phase1Data(t)
	server := httptest.NewServer(http.HandlerFunc(handleHealth))
	address, _ := url.Parse(server.URL)
	config.WebPort, _ = strconv.Atoi(address.Port())
	if err := runBackupCommand("", "", "unused"); err == nil || !strings.Contains(err.Error(), "running") {
		t.Errorf("restore while running: %v", err)
	}
	server.Close()
	if err := refuseWhileRunning(); err != nil {
		t.Errorf("stopped tracker reported as running: %v", err)
	}
	if err := runBackupCommand("a", "b", ""); err == nil {
		t.Error("two commands accepted at once")
	}
}

func TestBackupFollowsLinksButRestoreRefusesThem(t *testing.T) {
	folder := backupFixture(t)
	real := filepath.Join(t.TempDir(), "real.json")
	link := userSavedJobsFile("linked")
	os.WriteFile(real, []byte(`{"jobs":[]}`), 0600)
	if err := os.Symlink(real, link); err != nil {
		t.Skip("symlinks unavailable")
	}
	file, files, err := createBackup(folder, backupTime)
	if err != nil || string(files["saved_jobs/linked.json"]) != `{"jobs":[]}` {
		t.Fatalf("link not backed up: %v", err)
	}
	before := snapshot(t)
	if _, _, err := restoreBackup(file, backupTime); err == nil || !strings.Contains(err.Error(), "link") || !sameFiles(before, snapshot(t)) {
		t.Errorf("restore over a link: %v", err)
	}
	// The same applies when the data directory is itself a link.
	actual := config.DataDir
	config.DataDir = filepath.Join(t.TempDir(), "data")
	if err := os.Symlink(actual, config.DataDir); err != nil {
		t.Fatal(err)
	}
	if _, _, err := restoreBackup(file, backupTime); err == nil || !strings.Contains(err.Error(), "link") {
		t.Errorf("restore over a link in a linked data directory: %v", err)
	}
	os.Remove(link)
	// Logs are never moved, so a linked one is fine, as is a trailing slash.
	os.Remove(filepath.Join(actual, "cron.log"))
	os.Symlink(real, filepath.Join(actual, "cron.log"))
	os.Mkdir(filepath.Join(actual, replacedPrefix+"old"), 0700)
	os.Symlink(real, filepath.Join(actual, replacedPrefix+"old", "users.json"))
	config.DataDir += string(filepath.Separator)
	if _, _, err := restoreBackup(file, backupTime); err != nil || !sameFiles(files, snapshot(t)) {
		t.Error(err)
	}
}

func TestBackupWhileResultsAreBeingRemoved(t *testing.T) {
	folder := backupFixture(t)
	stop, done := make(chan struct{}), make(chan struct{})
	go func() {
		defer close(done)
		for i := 0; ; i++ {
			select {
			case <-stop:
				return
			default:
				deleteSearchResults(saveSearchResults("churn", i))
				time.Sleep(5 * time.Millisecond)
			}
		}
	}()
	for i := 0; i < 20; i++ {
		if _, _, err := createBackup(folder, backupTime.Add(time.Duration(i)*time.Second)); err != nil {
			t.Error(err)
		}
	}
	close(stop)
	<-done
}
