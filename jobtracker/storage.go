package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/http"
	"os"
	"path/filepath"
)

// errStoreDamaged means a file exists but its contents can't be trusted. Callers
// must keep the file and report the problem, never continue as if it were empty.
var errStoreDamaged = errors.New("damaged file")

var storeRename = os.Rename

// readStore decodes a JSON object that must contain field. A missing file is a
// normal empty store: it returns false with no error.
func readStore(path, field string, out interface{}) (bool, error) {
	data, err := os.ReadFile(path)
	if os.IsNotExist(err) && !brokenLink(path) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	if err := decodeStore(data, field, out); err != nil {
		return false, fmt.Errorf("%s: %w", filepath.Base(path), err)
	}
	return true, nil
}

func decodeStore(data []byte, field string, out interface{}) error {
	var shape map[string]json.RawMessage
	if json.Unmarshal(data, &shape) != nil || shape[field] == nil || json.Unmarshal(data, out) != nil {
		return errStoreDamaged
	}
	return nil
}

func brokenLink(path string) bool {
	info, err := os.Lstat(path)
	if err != nil || info.Mode()&os.ModeSymlink == 0 {
		return false
	}
	_, err = os.Stat(path)
	return err != nil
}

// writeStore replaces path in one step, so a crash or full disk leaves either the
// old file or the new one, never a partial file. Only the owner can read it.
func writeStore(path string, data []byte) error {
	// Replace the file a symlink points to, not the link itself.
	if target, err := filepath.EvalSymlinks(path); err == nil {
		path = target
	} else if brokenLink(path) {
		return err // For example, its disk isn't mounted. Don't start a second copy.
	}
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0700); err != nil {
		return err
	}
	file, err := os.CreateTemp(dir, ".store-*")
	if err != nil {
		return err
	}
	defer os.Remove(file.Name())
	defer file.Close()
	if err = file.Chmod(0600); err != nil {
		return err
	}
	if _, err = file.Write(data); err != nil {
		return err
	}
	if err = file.Sync(); err != nil {
		return err
	}
	if err = file.Close(); err != nil {
		return err
	}
	if err = storeRename(file.Name(), path); err != nil {
		return err
	}
	syncFolder(dir)
	return nil
}

// syncFolder makes a rename survive a power cut. Best effort: some systems
// can't sync a folder, and the file itself is already saved.
func syncFolder(dir string) {
	if folder, err := os.Open(dir); err == nil {
		folder.Sync()
		folder.Close()
	}
}

// storeError reports a storage failure without exposing paths or file contents.
func storeError(w http.ResponseWriter, what string, err error) {
	log.Printf("Storage error (%s): %v", what, err)
	if errors.Is(err, errStoreDamaged) {
		jsonError(w, "The "+what+" file is damaged and was left unchanged. Restore it from a backup, or move it aside to start again.", http.StatusInternalServerError)
		return
	}
	jsonError(w, "Cannot read or save "+what+". Nothing was changed; check disk space and file access.", http.StatusInternalServerError)
}
