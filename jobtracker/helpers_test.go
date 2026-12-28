package main

import "os"

// Test shorthands: a storage error here is a broken fixture, not a result.
func must[T any](value T, err error) T {
	if err != nil {
		panic(err)
	}
	return value
}

func ensureHistoryDir() {
	os.MkdirAll(historyDir(), 0700)
	os.MkdirAll(searchResultsDir(), 0700)
}
func ensureSavedJobsDir()                                 { os.MkdirAll(savedJobsDir(), 0700) }
func loadTokens() *TokenStoreData                         { return must(readTokensUnsafe()) }
func getUserHistory(username string) []SearchHistoryEntry { return must(readHistory(username)) }
func getUserSavedJobsList(username string) []SavedJob     { return must(readSavedJobs(username)) }
func loadUserHistory(username string) *UserHistory        { return must(readHistoryUnsafe(username)) }
