package main

import (
	"io/fs"
	"log"
	"os"
	"path/filepath"
	"strings"
	"time"
)

const (
	descriptionsName = "postings"
	keepDescriptions = 90 * 24 * time.Hour // After no saved job uses it.
)

// descriptionArgs has the scraper keep the text of the descriptions it reads,
// for later features. The text never leaves the server.
func descriptionArgs() []string {
	return []string{"-descriptions", filepath.Join(config.DataDir, descriptionsName)}
}

// pruneDescriptions deletes the texts that no saved job uses any more.
func pruneDescriptions(now time.Time) {
	used := make(map[string]bool)
	main, err := readJobStore()
	stores := []JobStore{main}
	for _, list := range readyLists {
		store, _, listErr := list.read()
		if listErr != nil {
			err = listErr
		}
		stores = append(stores, store)
	}
	if err != nil {
		log.Printf("Old descriptions are kept, as a list can't be read: %v", err)
		return
	}
	for _, store := range stores {
		for _, job := range store.Jobs {
			if job.Details != nil {
				used[job.Details.Text] = true
			}
		}
	}
	filepath.WalkDir(filepath.Join(config.DataDir, descriptionsName), func(path string, entry fs.DirEntry, err error) error {
		if err != nil || !entry.Type().IsRegular() {
			return nil
		}
		hash, isText := strings.CutSuffix(entry.Name(), ".gz")
		if !isText && !strings.HasPrefix(entry.Name(), ".part-") || used[hash] {
			return nil
		}
		// The scraper renews the time of a text whenever it reads it again.
		if info, err := entry.Info(); err == nil && now.Sub(info.ModTime()) > keepDescriptions {
			os.Remove(path)
		}
		return nil
	})
}
