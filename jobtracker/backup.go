package main

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

// A backup is one .tar.gz holding manifest.json, then every data file under
// data/. The manifest lists each file's size and SHA-256.
const (
	backupVersion     = 1
	backupManifest    = "manifest.json"
	replacedPrefix    = "before-restore-"
	restoreMarker     = ".restore-incomplete"
	restoreStaging    = ".restore-staging"
	maxBackupContents = 2 << 30 // Stops a corrupt archive from filling the disk.
)

type backupFile struct {
	Path   string `json:"path"`
	Size   int    `json:"size"`
	SHA256 string `json:"sha256"`
}

type backupInfo struct {
	Version   int          `json:"version"`
	CreatedAt time.Time    `json:"created_at"`
	Files     []backupFile `json:"files"`
}

func runBackupCommand(backupTo, checkFile, restoreFile string) error {
	chosen := 0
	for _, value := range []string{backupTo, checkFile, restoreFile} {
		if value != "" {
			chosen++
		}
	}
	if chosen != 1 {
		return errors.New("choose one of -backup, -check-backup and -restore")
	}
	switch {
	case backupTo != "":
		file, files, err := createBackup(backupTo, time.Now())
		if err != nil {
			return err
		}
		fmt.Printf("Backup saved and checked: %s\n%s\n", file, describeBackup(files))
		fmt.Println("It holds password hashes and Telegram tokens, so keep it private, with a copy on another device.")
		fmt.Println("Not included: .env and config.yaml. Copy those separately.")
	case checkFile != "":
		info, files, err := readBackup(checkFile)
		if err != nil {
			return err
		}
		fmt.Printf("Backup is complete and readable. Created %s.\n%s\n", info.CreatedAt.Local().Format("2006-01-02 15:04"), describeBackup(files))
	default:
		if err := refuseWhileRunning(); err != nil {
			return err
		}
		replaced, files, err := restoreBackup(restoreFile, time.Now())
		if err != nil {
			return err
		}
		fmt.Printf("Restored to %s\n%s\n", config.DataDir, describeBackup(files))
		if replaced != "" {
			fmt.Printf("Your previous data was kept in %s. Delete it once you have checked the restore.\n", replaced)
		}
		fmt.Println("Accounts, passwords, invitations and alert schedules are as they were in the backup. Now start the tracker.")
	}
	return nil
}

// skipInBackup leaves out temporary files, logs and data set aside by a restore.
// name is relative to the data directory. Restores only use its top level, where
// user files, whatever their owner is called, never are.
func skipInBackup(name string) bool {
	folder, base := path.Split(name)
	if folder == "" && base == descriptionsName {
		return true // Large, and the scans read them again. A restore leaves them in place.
	}
	if folder == "" && (strings.HasPrefix(base, replacedPrefix) || strings.HasPrefix(base, ".restore-")) {
		return true
	}
	for _, prefix := range []string{".store-", ".jobs-", ".alerts-"} {
		if strings.HasPrefix(base, prefix) {
			return true
		}
	}
	return strings.HasSuffix(base, ".log")
}

func collectData(root string) (map[string][]byte, error) {
	files := make(map[string][]byte)
	var visit func(relative string) error
	visit = func(relative string) error {
		entries, err := os.ReadDir(filepath.Join(root, filepath.FromSlash(relative)))
		if err != nil {
			return err
		}
		for _, entry := range entries {
			name := path.Join(relative, entry.Name())
			if skipInBackup(name) {
				continue
			}
			full := filepath.Join(root, filepath.FromSlash(name))
			info, err := os.Stat(full) // Follows links, so the backup holds the data itself.
			if err != nil {
				return err
			}
			switch {
			case info.IsDir() && entry.Type()&os.ModeSymlink != 0:
				return fmt.Errorf("%s is a link to a folder, which backups don't support", name)
			case info.IsDir():
				err = visit(name)
			case info.Mode().IsRegular():
				files[name], err = os.ReadFile(full)
			default:
				err = fmt.Errorf("%s is not a regular file", name)
			}
			if err != nil {
				return err
			}
		}
		return nil
	}
	return files, visit("")
}

// checkData applies the same rules the tracker uses when it reads each file.
func checkData(files map[string][]byte) error {
	var damaged []string
	for name, data := range files {
		folder, base := path.Split(name)
		var err error
		switch {
		case name == "users.json":
			_, err = decodeUsers(data)
		case name == "tokens.json":
			err = decodeStore(data, "tokens", &TokenStoreData{})
		case name == "jobs.json":
			err = decodeStore(data, "jobs", &JobStore{})
		case name == "pay_history.json":
			err = decodeStore(data, "days", &payHistory{})
		case name == "usage.json":
			err = decodeStore(data, "days", &usageTotals{})
		case name == "claude_spend.json":
			_, err = decodeClaudeSpend(data)
		case name == "ollama_use.json":
			_, err = decodeOllamaUse(data)
		case name == "push_key.json":
			_, err = decodePushKey(data)
		case !strings.HasSuffix(base, ".json"):
		case folder == "saved_jobs/":
			err = decodeStore(data, "jobs", &UserSavedJobs{})
		case folder == "lists/":
			err = decodeStore(data, "jobs", &JobStore{})
		case folder == "history/":
			err = decodeStore(data, "entries", &UserHistory{})
		case folder == "alerts/":
			err = decodeAlerts(data, &UserAlertConfig{})
		case folder == "profiles/":
			err = decodeStore(data, "profile", &storedProfile{})
		case folder == "email_alerts/":
			err = decodeStore(data, "alerts", &UserEmailAlerts{})
		case folder == "search_results/":
			if !json.Valid(data) {
				err = errStoreDamaged
			}
		}
		if err != nil {
			damaged = append(damaged, name)
		}
	}
	if len(damaged) > 0 {
		sort.Strings(damaged)
		return fmt.Errorf("damaged data: %s", strings.Join(damaged, ", "))
	}
	return nil
}

func describeBackup(files map[string][]byte) string {
	var accounts, jobs, saved, searches int
	for name, data := range files {
		switch folder, _ := path.Split(name); {
		case name == "users.json":
			if store, err := decodeUsers(data); err == nil {
				accounts = len(store.Users)
			}
		case name == "jobs.json":
			var store JobStore
			json.Unmarshal(data, &store)
			jobs = len(store.Jobs)
		case folder == "saved_jobs/":
			var store UserSavedJobs
			json.Unmarshal(data, &store)
			saved += len(store.Jobs)
		case folder == "history/":
			var store UserHistory
			json.Unmarshal(data, &store)
			searches += len(store.Entries)
		}
	}
	return fmt.Sprintf("Contents: accounts %d, tracked jobs %d, saved jobs %d, history entries %d, files %d.", accounts, jobs, saved, searches, len(files))
}

func createBackup(folder string, now time.Time) (string, map[string][]byte, error) {
	if err := restoreInterrupted(); err != nil {
		return "", nil, err
	}
	files, err := collectData(config.DataDir)
	// A running tracker may remove an old search result while its folder is read.
	for try := 0; try < 20 && os.IsNotExist(err); try++ {
		time.Sleep(50 * time.Millisecond)
		files, err = collectData(config.DataDir)
	}
	if err == nil {
		err = restoreInterrupted() // One may have started meanwhile.
	}
	if err != nil {
		return "", nil, fmt.Errorf("cannot read the data directory: %w", err)
	}
	if len(files) == 0 {
		return "", nil, fmt.Errorf("nothing to back up in %s", config.DataDir)
	}
	if err := checkData(files); err != nil {
		return "", nil, fmt.Errorf("no backup was made: %w. Restore the listed files, or rename them so they no longer end in .json", err)
	}
	inside, err := isInside(folder, config.DataDir)
	if err != nil {
		return "", nil, err
	}
	if inside {
		return "", nil, errors.New("choose a backup folder outside the data directory")
	}
	if err := os.MkdirAll(folder, 0700); err != nil {
		return "", nil, err
	}

	info := backupInfo{Version: backupVersion, CreatedAt: now.UTC()}
	for name, data := range files {
		sum := sha256.Sum256(data)
		info.Files = append(info.Files, backupFile{Path: name, Size: len(data), SHA256: hex.EncodeToString(sum[:])})
	}
	sort.Slice(info.Files, func(i, j int) bool { return info.Files[i].Path < info.Files[j].Path })

	target := filepath.Join(folder, "salarysleuth-"+now.Format("20060102-150405")+".tar.gz")
	if _, err := os.Lstat(target); !os.IsNotExist(err) {
		return "", nil, fmt.Errorf("%s already exists", target)
	}
	temporary, err := os.CreateTemp(folder, ".salarysleuth-*") // Created with mode 0600.
	if err != nil {
		return "", nil, err
	}
	defer os.Remove(temporary.Name())
	defer temporary.Close()
	if err := writeArchive(temporary, info, files); err != nil {
		return "", nil, err
	}
	if err := temporary.Sync(); err != nil {
		return "", nil, err
	}
	if err := temporary.Close(); err != nil {
		return "", nil, err
	}
	// Read it back before giving it its real name: an existing backup file is a good one.
	if _, _, err := readBackup(temporary.Name()); err != nil {
		return "", nil, fmt.Errorf("the new backup failed its check: %w", err)
	}
	if err := os.Rename(temporary.Name(), target); err != nil {
		return "", nil, err
	}
	syncFolder(folder)
	return target, files, nil
}

func writeArchive(out io.Writer, info backupInfo, files map[string][]byte) error {
	manifest, err := json.MarshalIndent(info, "", "  ")
	if err != nil {
		return err
	}
	compressed := gzip.NewWriter(out)
	archive := tar.NewWriter(compressed)
	add := func(name string, data []byte) error {
		if err := archive.WriteHeader(&tar.Header{Name: name, Mode: 0600, Size: int64(len(data)), ModTime: info.CreatedAt}); err != nil {
			return err
		}
		_, err := archive.Write(data)
		return err
	}
	if err := add(backupManifest, manifest); err != nil {
		return err
	}
	for _, file := range info.Files {
		if err := add("data/"+file.Path, files[file.Path]); err != nil {
			return err
		}
	}
	if err := archive.Close(); err != nil {
		return err
	}
	return compressed.Close()
}

// readBackup returns the contents only if everything matches the manifest.
func readBackup(file string) (backupInfo, map[string][]byte, error) {
	fail := func(reason string) (backupInfo, map[string][]byte, error) {
		return backupInfo{}, nil, fmt.Errorf("%s is not a usable backup: %s", filepath.Base(file), reason)
	}
	source, err := os.Open(file)
	if err != nil {
		return backupInfo{}, nil, err
	}
	defer source.Close()
	compressed, err := gzip.NewReader(source)
	if err != nil {
		return fail("it is not a .tar.gz file")
	}
	limited := io.LimitReader(compressed, maxBackupContents)
	archive := tar.NewReader(limited)
	contents := make(map[string][]byte)
	for {
		header, err := archive.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			return fail("it is cut short or damaged")
		}
		if _, repeated := contents[header.Name]; repeated || header.Typeflag != tar.TypeReg {
			return fail("it has unexpected contents")
		}
		data, err := io.ReadAll(archive)
		if err != nil {
			return fail("it is cut short or damaged")
		}
		contents[header.Name] = data
	}
	// Reading to the end makes gzip verify its own checksum too.
	if _, err := io.Copy(io.Discard, limited); err != nil {
		return fail("it is cut short or damaged")
	}

	var info backupInfo
	if json.Unmarshal(contents[backupManifest], &info) != nil || info.Version == 0 {
		return fail("its file list is missing")
	}
	if info.Version != backupVersion {
		return fail("it was made by a newer version of the tracker")
	}
	files := make(map[string][]byte)
	for _, listed := range info.Files {
		data, present := contents["data/"+listed.Path]
		sum := sha256.Sum256(data)
		if !present || len(data) != listed.Size || hex.EncodeToString(sum[:]) != listed.SHA256 {
			return fail(fmt.Sprintf("%q is missing or changed", listed.Path))
		}
		if !safeBackupPath(listed.Path) {
			return fail("it has unexpected contents")
		}
		files[listed.Path] = data
	}
	if len(files) == 0 || len(contents) != len(files)+1 {
		return fail("it has unexpected contents")
	}
	if err := checkData(files); err != nil {
		return fail(err.Error())
	}
	return info, files, nil
}

// safeBackupPath accepts only plain relative names that a backup would create.
func safeBackupPath(name string) bool {
	if name == "" || path.Clean(name) != name || strings.Contains(name, "\\") {
		return false
	}
	parts := strings.Split(name, "/")
	for i, part := range parts {
		// Check each parent folder too: a backup never enters a skipped one.
		if part == "" || part == "." || part == ".." || skipInBackup(strings.Join(parts[:i+1], "/")) {
			return false
		}
	}
	return true
}

// restoreBackup replaces the data directory's contents. It moves entries instead
// of the directory itself, which may be a Docker mount. Nothing is deleted.
func restoreBackup(file string, now time.Time) (string, map[string][]byte, error) {
	_, files, err := readBackup(file)
	if err != nil {
		return "", nil, err
	}
	root := config.DataDir
	if err := os.MkdirAll(root, 0700); err != nil {
		return "", nil, err
	}
	// The data directory itself may be a link: work in the folder it points to.
	root, err = filepath.EvalSymlinks(root)
	if err != nil {
		return "", nil, err
	}
	if err := refuseLinks(root); err != nil {
		return "", nil, err
	}
	staging := filepath.Join(root, restoreStaging)
	if err := os.RemoveAll(staging); err != nil { // Only ever holds an unfinished copy of a backup.
		return "", nil, err
	}
	defer os.RemoveAll(staging)
	for name, data := range files {
		if err := writeStore(filepath.Join(staging, filepath.FromSlash(name)), data); err != nil {
			return "", nil, fmt.Errorf("nothing was changed: %w", err)
		}
	}

	if err := errors.Join(keepJobEvents(root, staging), keepUsage(root, staging), keepClaudeSpend(root, staging), keepOllamaUse(root, staging)); err != nil {
		return "", nil, fmt.Errorf("nothing was changed: %w", err)
	}

	replaced := filepath.Join(root, replacedPrefix+now.Format("20060102-150405"))
	if err := os.Mkdir(replaced, 0700); err != nil {
		return "", nil, fmt.Errorf("nothing was changed: %w", err)
	}
	marker := filepath.Join(root, restoreMarker)
	_, markerErr := os.Lstat(marker)
	alreadyInterrupted := markerErr == nil
	if err := writeStore(marker, []byte("A restore did not finish.\n")); err != nil {
		os.Remove(replaced)
		return "", nil, fmt.Errorf("nothing was changed: %w", err)
	}
	var moved [][2]string
	move := func(from, to string) error {
		err := storeRename(from, to)
		if err == nil {
			moved = append(moved, [2]string{from, to})
		}
		return err
	}
	swap := func() error {
		current, err := os.ReadDir(root)
		if err != nil {
			return err
		}
		for _, entry := range current {
			if name := entry.Name(); !skipInBackup(name) {
				if err := move(filepath.Join(root, name), filepath.Join(replaced, name)); err != nil {
					return err
				}
			}
		}
		fresh, err := os.ReadDir(staging)
		if err != nil {
			return err
		}
		for _, entry := range fresh {
			if err := move(filepath.Join(staging, entry.Name()), filepath.Join(root, entry.Name())); err != nil {
				return err
			}
		}
		return nil
	}
	if err := swap(); err != nil {
		for i := len(moved) - 1; i >= 0; i-- {
			if undoErr := os.Rename(moved[i][1], moved[i][0]); undoErr != nil {
				return "", nil, fmt.Errorf("restore failed (%v) and could not be undone (%v). Your previous data is in %s", err, undoErr, replaced)
			}
		}
		os.Remove(replaced)
		if !alreadyInterrupted {
			os.Remove(marker)
		}
		return "", nil, fmt.Errorf("restore failed and your data was put back: %w", err)
	}
	syncFolder(replaced)
	syncFolder(root)
	if err := os.Remove(marker); err != nil {
		return "", nil, err
	}
	syncFolder(root)
	if os.Remove(replaced) == nil { // Succeeds only when there was nothing to keep.
		replaced = ""
	}
	return replaced, files, nil
}

// refuseLinks stops a restore that would move a link: a relative one would stop
// working in the before-restore folder.
func refuseLinks(root string) error {
	return filepath.Walk(root, func(full string, info os.FileInfo, err error) error {
		if err != nil || full == root {
			return err
		}
		if filepath.Dir(full) == root && skipInBackup(info.Name()) { // Never moved.
			if info.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		if info.Mode()&os.ModeSymlink != 0 {
			return fmt.Errorf("nothing was changed: %s is a link. Replace it with the file it points to, then restore", full)
		}
		return nil
	})
}

// restoreInterrupted stops the tracker from starting on half-restored data,
// where a missing users.json would look like a new installation.
func restoreInterrupted() error {
	if _, err := os.Lstat(filepath.Join(config.DataDir, restoreMarker)); os.IsNotExist(err) {
		return nil
	}
	return fmt.Errorf("a restore in %s did not finish. Run -restore again with the same backup; earlier data is in its %s folders", config.DataDir, replacedPrefix+"*")
}

func refuseWhileRunning() error {
	client := &http.Client{Timeout: 2 * time.Second, Transport: &http.Transport{Proxy: nil}}
	hosts := []string{"127.0.0.1"}
	if host := os.Getenv("WEB_BIND_HOST"); host != "" {
		hosts = append(hosts, host)
	}
	for _, host := range hosts {
		response, err := client.Get("http://" + net.JoinHostPort(host, fmt.Sprint(config.WebPort)) + "/health")
		if err != nil {
			continue
		}
		body, _ := io.ReadAll(io.LimitReader(response.Body, 4096))
		response.Body.Close()
		if response.StatusCode == http.StatusOK && string(bytes.TrimSpace(body)) == "OK" {
			return fmt.Errorf("the tracker is running on port %d. Stop it and any scheduled scrape, then restore", config.WebPort)
		}
	}
	return nil
}

func isInside(child, parent string) (bool, error) {
	var resolved [2]string
	for i, name := range []string{child, parent} {
		absolute, err := filepath.Abs(name)
		if err != nil {
			return false, err
		}
		// The backup folder may not exist yet: resolve its nearest existing parent.
		for missing := ""; ; {
			if real, err := filepath.EvalSymlinks(absolute); err == nil {
				resolved[i] = filepath.Join(real, missing)
				break
			} else if !os.IsNotExist(err) || filepath.Dir(absolute) == absolute {
				return false, err
			}
			missing = filepath.Join(filepath.Base(absolute), missing)
			absolute = filepath.Dir(absolute)
		}
	}
	relative, err := filepath.Rel(resolved[1], resolved[0])
	if err != nil {
		return false, nil
	}
	return relative != ".." && !strings.HasPrefix(relative, ".."+string(filepath.Separator)), nil
}
