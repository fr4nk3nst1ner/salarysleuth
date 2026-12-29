package main

import (
	"encoding/json"
	"fmt"
	"path/filepath"
	"sync"
	"time"
)

type SavedJob struct {
	JobID    string    `json:"job_id"`
	Company  string    `json:"company"`
	Title    string    `json:"title"`
	Location string    `json:"location"`
	URL      string    `json:"url"`
	Source   string    `json:"source"`
	Salary   string    `json:"salary,omitempty"`
	SavedAt  time.Time `json:"saved_at"`
	Note     string    `json:"note,omitempty"`
}

type UserSavedJobs struct {
	Username string     `json:"username"`
	Jobs     []SavedJob `json:"jobs"`
}

var savedJobsMu sync.RWMutex

const maxSavedJobs = 1000

var errTooManySavedJobs = fmt.Errorf("You can save up to %d jobs. Remove some first.", maxSavedJobs)

func savedJobsDir() string {
	return filepath.Join(config.DataDir, "saved_jobs")
}

func userSavedJobsFile(username string) string {
	return filepath.Join(savedJobsDir(), username+".json")
}

func readSavedJobsUnsafe(username string) (*UserSavedJobs, error) {
	saved := UserSavedJobs{}
	if _, err := readStore(userSavedJobsFile(username), "jobs", &saved); err != nil {
		return nil, err
	}
	saved.Username = username
	if saved.Jobs == nil {
		saved.Jobs = []SavedJob{}
	}
	return &saved, nil
}

func saveUserSavedJobsUnsafe(data *UserSavedJobs) error {
	out, err := json.MarshalIndent(data, "", "  ")
	if err != nil {
		return err
	}
	return writeStore(userSavedJobsFile(data.Username), out)
}

func addSavedJob(username string, job SavedJob) (bool, error) {
	savedJobsMu.Lock()
	defer savedJobsMu.Unlock()

	store, err := readSavedJobsUnsafe(username)
	if err != nil {
		return false, err
	}
	for _, j := range store.Jobs {
		if j.JobID == job.JobID {
			return false, nil // already saved
		}
	}
	if len(store.Jobs) >= maxSavedJobs {
		return false, errTooManySavedJobs
	}
	store.Jobs = append(store.Jobs, job)
	if err := saveUserSavedJobsUnsafe(store); err != nil {
		return false, err
	}
	return true, nil
}

func removeSavedJob(username, jobID string) (bool, error) {
	savedJobsMu.Lock()
	defer savedJobsMu.Unlock()

	store, err := readSavedJobsUnsafe(username)
	if err != nil {
		return false, err
	}
	found := false
	filtered := make([]SavedJob, 0, len(store.Jobs))
	for _, j := range store.Jobs {
		if j.JobID == jobID {
			found = true
			continue
		}
		filtered = append(filtered, j)
	}
	if !found {
		return false, nil
	}
	store.Jobs = filtered
	if err := saveUserSavedJobsUnsafe(store); err != nil {
		return false, err
	}
	return true, nil
}

// readSavedJobs returns the newest saved job first.
func readSavedJobs(username string) ([]SavedJob, error) {
	savedJobsMu.RLock()
	defer savedJobsMu.RUnlock()
	store, err := readSavedJobsUnsafe(username)
	if err != nil {
		return nil, err
	}
	jobs := store.Jobs
	for i, j := 0, len(jobs)-1; i < j; i, j = i+1, j-1 {
		jobs[i], jobs[j] = jobs[j], jobs[i]
	}
	return jobs, nil
}
