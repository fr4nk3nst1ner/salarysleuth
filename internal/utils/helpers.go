package utils

import (
	"fmt"
	"math/rand"
	"net/url"
	"strconv"
	"strings"
	"time"
)

const (
	maxRetries = 5
	minDelay   = 200 * time.Millisecond
	maxDelay   = 500 * time.Second
	maxWorkers = 10
)

var userAgent = "Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/91.0.4472.124 Safari/537.36"

// AddRandomQueryParams adds random query parameters to a URL to avoid caching
func AddRandomQueryParams(baseURL string) string {
	u, err := url.Parse(baseURL)
	if err != nil {
		return baseURL
	}

	q := u.Query()
	q.Set("r", RandomString(8))
	q.Set("t", time.Now().Format("20060102150405"))
	u.RawQuery = q.Encode()

	return u.String()
}

// RandomString generates a random string of specified length
func RandomString(n int) string {
	const letters = "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ"
	b := make([]byte, n)
	for i := range b {
		b[i] = letters[rand.Intn(len(letters))]
	}
	return string(b)
}

// ExtractNumericValue extracts numeric value from a salary string
func ExtractNumericValue(salaryStr string) int {
	// Remove any currency symbols, commas, and spaces
	salaryStr = strings.TrimSpace(salaryStr)
	salaryStr = strings.ReplaceAll(salaryStr, "$", "")
	salaryStr = strings.ReplaceAll(salaryStr, ",", "")

	// Handle "K" suffix (e.g., "100K" -> 100000)
	if strings.Contains(strings.ToUpper(salaryStr), "K") {
		salaryStr = strings.ToUpper(salaryStr)
		salaryStr = strings.ReplaceAll(salaryStr, "K", "")
		if val, err := strconv.Atoi(salaryStr); err == nil {
			return val * 1000
		}
	}

	// Try to parse the numeric value
	if val, err := strconv.Atoi(salaryStr); err == nil {
		return val
	}

	return 0
}

// FormatSalary formats a numeric salary as a string with proper formatting
func FormatSalary(salary string) string {
	// If salary is empty or "Not Available", return as is
	if salary == "" || salary == "Not Available" || salary == "No Data" {
		return salary
	}

	// Extract numeric value
	value := ExtractNumericValue(salary)
	if value == 0 {
		return salary // Return original if parsing fails
	}

	// Format with comma separators and dollar sign
	return fmt.Sprintf("$%s", formatNumberWithCommas(value))
}

// formatNumberWithCommas adds commas to a number for better readability
func formatNumberWithCommas(n int) string {
	// Convert number to string
	numStr := strconv.Itoa(n)

	// Add commas every 3 digits from the right
	for i := len(numStr) - 3; i > 0; i -= 3 {
		numStr = numStr[:i] + "," + numStr[i:]
	}

	return numStr
}

// IsValidSource checks if the source is supported
func IsValidSource(source string) bool {
	validSources := map[string]bool{
		"greenhouse": true,
		"lever":      true,
		"ashby":      true,
		"linkedin":   true,
		"monster":    true,
		"indeed":     true,
	}
	return validSources[strings.ToLower(source)]
}

// NormalizeGreenhouseURL normalizes Greenhouse job URLs
func NormalizeGreenhouseURL(jobURL string) string {
	if strings.Contains(jobURL, "boards.greenhouse.io") {
		return jobURL
	}

	parts := strings.Split(jobURL, "/")
	for i, part := range parts {
		if part == "jobs" && i+1 < len(parts) {
			jobID := parts[i+1]
			company := parts[2]
			return fmt.Sprintf("https://boards.greenhouse.io/embed/job_app?for=%s&token=%s", company, jobID)
		}
	}
	return jobURL
}

// IsValidJob checks if a job matches the search criteria
func IsValidJob(title, location, titleKeyword string, remoteOnly, internshipsOnly, topPayOnly bool, company string) bool {
	title = strings.ToLower(title)
	location = strings.ToLower(location)
	titleKeyword = strings.ToLower(titleKeyword)

	if titleKeyword != "" && !strings.Contains(title, titleKeyword) {
		return false
	}

	if remoteOnly {
		// Check for various remote indicators in the location
		isRemote := strings.Contains(location, "remote") ||
			strings.Contains(location, "anywhere") ||
			strings.Contains(location, "work from home") ||
			strings.Contains(location, "wfh") ||
			strings.Contains(title, "remote") ||
			// LinkedIn often lists nationwide remote jobs as "United States"
			(strings.Contains(location, "united states") && !strings.Contains(location, ",")) ||
			// Check for remote indicators in the title
			strings.Contains(title, "work from home") ||
			strings.Contains(title, "wfh")

		if !isRemote {
			return false
		}
	}

	if internshipsOnly && !strings.Contains(title, "intern") && !strings.Contains(title, "internship") {
		return false
	}

	if topPayOnly && !IsTopPayingCompany(company) {
		return false
	}

	return true
}
