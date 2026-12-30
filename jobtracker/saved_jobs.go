package main

import (
	"encoding/json"
	"fmt"
	"net/http"
	"path/filepath"
	"sync"
	"time"
)

type SavedJob struct {
	JobID    string `json:"job_id"`
	Company  string `json:"company"`
	Title    string `json:"title"`
	Location string `json:"location"`
	URL      string `json:"url"`
	Source   string `json:"source"`
	Salary   string `json:"salary,omitempty"`
	// International is what the scan made of the location.
	International bool      `json:"international,omitempty"`
	SavedAt       time.Time `json:"saved_at"`
	Note          string    `json:"note,omitempty"`
	// Stage is how far an application is; empty means only saved.
	Stage   string     `json:"stage,omitempty"`
	StageAt *time.Time `json:"stage_at,omitempty"`
	Offer   *JobOffer  `json:"offer,omitempty"`
}

// applicationStages are the steps a saved job can be in, besides only saved.
var applicationStages = map[string]bool{"applied": true, "interviewing": true, "offer": true, "rejected": true}

type UserSavedJobs struct {
	Username string     `json:"username"`
	Jobs     []SavedJob `json:"jobs"`
}

var savedJobsMu sync.RWMutex

const (
	maxSavedJobs  = 1000
	maxSavedBytes = 3 << 20 // The whole file, which is read for every request.
	maxSavedText  = 300
	maxSavedNote  = 2000
	maxSavedID    = 200
	maxSavedURL   = 2000
)

var errTooManySavedJobs = fmt.Errorf("Your saved list is full (up to %d jobs). Remove some first.", maxSavedJobs)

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

// shortened keeps saved text to a size a real listing needs.
func (j SavedJob) shortened() SavedJob {
	for _, text := range []*string{&j.Company, &j.Title, &j.Location, &j.Source, &j.Salary} {
		*text = shorten(*text, maxSavedText)
	}
	j.Note = shorten(j.Note, maxSavedNote)
	return j
}

func shorten(text string, limit int) string {
	if runes := []rune(text); len(runes) > limit {
		return string(runes[:limit])
	}
	return text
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
	if out, err := json.MarshalIndent(store, "", "  "); err != nil || len(out) > maxSavedBytes {
		return false, errTooManySavedJobs
	}
	if err := saveUserSavedJobsUnsafe(store); err != nil {
		return false, err
	}
	return true, nil
}

// updateSavedJob changes the stage, the note or the offer; nil leaves one as
// it is, and an empty offer removes it.
func updateSavedJob(username, jobID string, stage, note *string, offer *JobOffer) (SavedJob, bool, error) {
	savedJobsMu.Lock()
	defer savedJobsMu.Unlock()

	store, err := readSavedJobsUnsafe(username)
	if err != nil {
		return SavedJob{}, false, err
	}
	for i := range store.Jobs {
		job := &store.Jobs[i]
		if job.JobID != jobID {
			continue
		}
		if stage != nil && *stage != job.Stage {
			now := time.Now()
			job.Stage, job.StageAt = *stage, &now
			if *stage == "" {
				job.StageAt = nil
			}
		}
		if note != nil {
			job.Note = shorten(*note, maxSavedNote)
		}
		if offer != nil {
			if job.Offer = offer; offer.empty() {
				job.Offer = nil
			}
		}
		if out, err := json.MarshalIndent(store, "", "  "); err != nil || len(out) > maxSavedBytes {
			return SavedJob{}, true, errTooManySavedJobs
		}
		return *job, true, saveUserSavedJobsUnsafe(store)
	}
	return SavedJob{}, false, nil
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

func handleSavedJobs(w http.ResponseWriter, r *http.Request) {
	username := r.Header.Get("X-Auth-User")

	switch r.Method {
	case http.MethodGet:
		stored := storageSpan(r.Context(), "read saved jobs")
		jobs, err := readSavedJobs(username)
		stored()
		if err != nil {
			storeError(w, "saved jobs", err)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(map[string]interface{}{
			"jobs":  jobs,
			"count": len(jobs),
		})

	case http.MethodPost:
		var req SavedJob
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			jsonError(w, "Invalid request", http.StatusBadRequest)
			return
		}
		if req.JobID == "" {
			jsonError(w, "job_id is required", http.StatusBadRequest)
			return
		}
		if len(req.JobID) > maxSavedID || len(req.URL) > maxSavedURL {
			jsonError(w, "This job's link is too long to save", http.StatusBadRequest)
			return
		}
		req = req.shortened()
		req.SavedAt, req.Stage, req.StageAt, req.Offer = time.Now(), "", nil, nil
		if !lockRequestAccount(w, r) {
			return
		}
		defer userStoreMu.RUnlock()
		added, err := addSavedJob(username, req)
		if err == errTooManySavedJobs {
			jsonError(w, err.Error(), http.StatusConflict)
			return
		}
		if err != nil {
			storeError(w, "saved jobs", err)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		if !added {
			json.NewEncoder(w).Encode(map[string]interface{}{
				"success":       true,
				"already_saved": true,
				"message":       "Job was already saved",
			})
		} else {
			countUse(r, requestUser(r), countSaved, "")
			json.NewEncoder(w).Encode(map[string]interface{}{
				"success": true,
				"message": "Job saved",
			})
		}

	case http.MethodPatch:
		var req struct {
			JobID string    `json:"job_id"`
			Stage *string   `json:"stage"`
			Note  *string   `json:"note"`
			Offer *JobOffer `json:"offer"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			jsonError(w, "Invalid request", http.StatusBadRequest)
			return
		}
		if req.Stage != nil && *req.Stage != "" && !applicationStages[*req.Stage] {
			jsonError(w, "Unknown stage", http.StatusBadRequest)
			return
		}
		if req.Offer != nil {
			if problem := req.Offer.problem(); problem != "" {
				jsonError(w, problem, http.StatusBadRequest)
				return
			}
		}
		if !lockRequestAccount(w, r) {
			return
		}
		defer userStoreMu.RUnlock()
		job, found, err := updateSavedJob(username, req.JobID, req.Stage, req.Note, req.Offer)
		if err == errTooManySavedJobs {
			jsonError(w, "Your saved list is full. Shorten some notes or remove some jobs first.", http.StatusConflict)
			return
		}
		if err != nil {
			storeError(w, "saved jobs", err)
			return
		}
		if !found {
			jsonError(w, "Job not found in saved list", http.StatusNotFound)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(job)

	case http.MethodDelete:
		var req struct {
			JobID string `json:"job_id"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			jsonError(w, "Invalid request", http.StatusBadRequest)
			return
		}
		if !lockRequestAccount(w, r) {
			return
		}
		defer userStoreMu.RUnlock()
		removed, err := removeSavedJob(username, req.JobID)
		if err != nil {
			storeError(w, "saved jobs", err)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		if removed {
			json.NewEncoder(w).Encode(map[string]interface{}{
				"success": true,
				"message": "Job removed from saved list",
			})
		} else {
			json.NewEncoder(w).Encode(map[string]interface{}{
				"success": false,
				"message": "Job not found in saved list",
			})
		}

	default:
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
	}
}
