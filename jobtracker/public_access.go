package main

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"fmt"
	"net/http"
	"net/netip"
	"os"
	"strings"
	"sync"
	"time"
)

// Each new search makes this server scrape other sites, so searches by the
// public are limited per person and in total. Invited accounts are only limited
// in how many run at once. Counts are kept in memory; a restart clears them.
const (
	guestRole       = "guest" // Never stored: decodeUsers accepts admin and user only.
	guestCookieName = "guest"
	signupCreator   = "signup"

	publicSearchPages      = 5
	maxPublicSearchWorkers = maxSearchWorkers - 2 // The rest is for invited accounts.
	maxPublicJobsPerSource = 300

	maxAccounts           = 1000
	maxPasswordLength     = 256
	maxUsageKeys          = 20000
	maxAuthenticatedBody  = 64 << 10
	searchCacheFor        = 6 * time.Hour
	maxCachedSearches     = 50
	allGuestSearches      = "all:guest-search"
	allPublicSearches     = "all:public-search"
	allSignups            = "all:signup"
	allPayReads           = "all:pay"
	signupBusyMessage     = "Too many new accounts right now. Try again later."
	publicSearchBusyReply = "The site has reached its limit for new searches. Popular searches still work, or try again later."
)

func publicSearchEnabled() bool { return os.Getenv("WEB_PUBLIC_SEARCH") == "true" }
func openSignupEnabled() bool   { return os.Getenv("WEB_OPEN_SIGNUP") == "true" }

// selfRegistered accounts were made without an invitation.
func (u User) selfRegistered() bool { return u.CreatedBy == signupCreator }
func (u User) public() bool         { return u.Role == guestRole || u.selfRegistered() }

func requestUser(r *http.Request) User {
	user, _ := r.Context().Value(requestAccountKey{}).(User)
	return user
}

// allowGuest is requireAuth, except that with WEB_PUBLIC_SEARCH=true a visitor
// without an account continues as a guest known only by a random cookie.
func allowGuest(next http.HandlerFunc) http.HandlerFunc {
	signedIn := requireAuth(next)
	return func(w http.ResponseWriter, r *http.Request) {
		if !publicSearchEnabled() || authenticationMode() != "login" || authenticateRequest(r) != nil {
			signedIn(w, r)
			return
		}
		if fromAnotherSite(r) {
			jsonError(w, "Open this site to search", http.StatusForbidden)
			return
		}
		secret := ""
		if cookie, err := r.Cookie(guestCookieName); err == nil && len(cookie.Value) >= 40 && len(cookie.Value) <= 64 {
			secret = cookie.Value
		} else {
			b := make([]byte, 32)
			if _, err := rand.Read(b); err != nil {
				jsonError(w, "Internal error", http.StatusInternalServerError)
				return
			}
			secret = base64.RawURLEncoding.EncodeToString(b)
			if r.Method == http.MethodPost {
				http.SetCookie(w, &http.Cookie{
					Name: guestCookieName, Value: secret, Path: "/api/search", HttpOnly: true,
					Secure: sentOverHTTPS(r), SameSite: http.SameSiteStrictMode, MaxAge: int(sessionMaxAge.Seconds()),
				})
			}
		}
		// Usernames can't contain a colon, so a guest can't match an account.
		name := fmt.Sprintf("guest:%x", sha256.Sum256([]byte(secret)))
		r.Body = http.MaxBytesReader(w, r.Body, maxAuthenticatedBody)
		r.Header.Set("X-Auth-User", name)
		r.Header.Set("X-Auth-Role", guestRole)
		next(w, withRequestAccount(r, User{Username: name, Role: guestRole}))
	}
}

// Alerts can start scans every day and hold account storage while sending, so
// they stay with people an admin invited.
func requireInvited(next http.HandlerFunc) http.HandlerFunc {
	return requireAuth(func(w http.ResponseWriter, r *http.Request) {
		if requestUser(r).selfRegistered() {
			jsonError(w, "Alerts are available to invited accounts only", http.StatusForbidden)
			return
		}
		next(w, r)
	})
}

// fromAnotherSite stops other websites, and other sites on this one's domain,
// from acting for a visitor. Programs and old browsers don't send the header.
func fromAnotherSite(r *http.Request) bool {
	site := r.Header.Get("Sec-Fetch-Site")
	return site == "cross-site" || site == "same-site"
}

// changeAllowed refuses changes that another site makes with a visitor's cookie.
func changeAllowed(w http.ResponseWriter, r *http.Request) bool {
	if r.Method != http.MethodGet && r.Method != http.MethodHead && fromAnotherSite(r) {
		jsonError(w, "Open this site to do that", http.StatusForbidden)
		return false
	}
	return true
}

// --- Usage limits ---

type usageRule struct {
	key    string
	limit  int
	window time.Duration
}

type usageCount struct {
	times  []time.Time
	window time.Duration // The longest this key is counted for.
}

type usageLimiter struct {
	mu     sync.Mutex
	counts map[string]*usageCount
}

func newUsageLimiter() *usageLimiter { return &usageLimiter{counts: make(map[string]*usageCount)} }

var publicUsage = newUsageLimiter()

// take counts one use under every rule, or none if any limit is reached. It
// returns how long to wait and the rule in the way.
func (l *usageLimiter) take(now time.Time, rules []usageRule) (undo func(), wait time.Duration, blocked string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	for _, rule := range rules {
		count := l.counts[rule.key]
		if count == nil {
			continue
		}
		recent := count.times
		for len(recent) > 0 && now.Sub(recent[0]) >= rule.window {
			recent = recent[1:]
		}
		if len(recent) >= rule.limit {
			if left := recent[len(recent)-rule.limit].Add(rule.window).Sub(now); left > wait {
				wait, blocked = left, rule.key
			}
		}
	}
	if wait > 0 {
		return nil, wait, blocked
	}
	if len(l.counts)+len(rules) > maxUsageKeys {
		for key, count := range l.counts {
			if now.Sub(count.times[len(count.times)-1]) >= count.window {
				delete(l.counts, key)
			}
		}
		// Still full: forget a few people at random, never the totals.
		for key := range l.counts {
			if len(l.counts)+len(rules) <= maxUsageKeys {
				break
			}
			if !strings.HasPrefix(key, "all:") {
				delete(l.counts, key)
			}
		}
	}
	keys := make(map[string]bool)
	for _, rule := range rules {
		count := l.counts[rule.key]
		if count == nil {
			count = &usageCount{}
			l.counts[rule.key] = count
		}
		if rule.window > count.window {
			count.window = rule.window
		}
		if !keys[rule.key] {
			keys[rule.key] = true
			for len(count.times) > 0 && now.Sub(count.times[0]) >= count.window {
				count.times = count.times[1:]
			}
			count.times = append(count.times, now)
		}
	}
	return func() {
		l.mu.Lock()
		defer l.mu.Unlock()
		for key := range keys {
			count := l.counts[key]
			if count == nil {
				continue
			}
			for i, at := range count.times {
				if at.Equal(now) {
					count.times = append(count.times[:i:i], count.times[i+1:]...)
					break
				}
			}
			if len(count.times) == 0 {
				delete(l.counts, key)
			}
		}
	}, 0, ""
}

// addressRules limits an address, and an IPv6 /48 (which one person can hold)
// at three times as much.
func addressRules(action, address string, limit int, window time.Duration) []usageRule {
	rules := []usageRule{{action + ":" + address, limit, window}}
	if prefix, err := netip.ParsePrefix(address); err == nil {
		if network, err := prefix.Addr().Prefix(48); err == nil {
			rules = append(rules, usageRule{action + ":" + network.String(), 3 * limit, window})
		}
	}
	return rules
}

// newSearchRules covers searches that scrape; repeatSearchRules covers those
// answered from recent results.
func newSearchRules(user User, address string) []usageRule {
	total := []usageRule{{allPublicSearches, 30, time.Hour}, {allPublicSearches, 150, 24 * time.Hour}}
	if user.Role == guestRole {
		rules := append(addressRules("search", address, 5, time.Hour), addressRules("search", address, 15, 24*time.Hour)...)
		return append(append(rules, usageRule{allGuestSearches, 100, 24 * time.Hour}), total...)
	}
	account := "account-search:" + user.Username
	rules := []usageRule{{account, 10, time.Hour}, {account, 30, 24 * time.Hour}}
	return append(append(rules, addressRules("member-search", address, 40, 24*time.Hour)...), total...)
}

func repeatSearchRules(address string) []usageRule {
	return addressRules("repeat", address, 60, time.Hour)
}

// limitWrites slows a self-registered account that keeps saving or changing
// things, since each change rewrites a file.
func limitWrites(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if user := requestUser(r); r.Method != http.MethodGet && user.selfRegistered() {
			rules := []usageRule{{"write:" + user.Username, 300, time.Hour}}
			if _, wait, _ := publicUsage.take(time.Now(), rules); wait > 0 {
				w.Header().Set("Retry-After", fmt.Sprint(int(wait/time.Second)+1))
				jsonError(w, fmt.Sprintf("Too many changes. Try again in %s.", waitText(wait)), http.StatusTooManyRequests)
				return
			}
		}
		next(w, r)
	}
}

// payReadAllowed keeps public searches from using up LinkedIn's patience.
func payReadAllowed(public bool) bool {
	if !public {
		return true
	}
	_, wait, _ := publicUsage.take(time.Now(), []usageRule{{allPayReads, 600, time.Hour}})
	return wait == 0
}

func signupAttemptRules(address string) []usageRule {
	return addressRules("signup-try", address, 20, time.Hour)
}

func signupRules(address string) []usageRule {
	return append(addressRules("signup", address, 3, 24*time.Hour), usageRule{allSignups, 50, 24 * time.Hour})
}

func waitText(wait time.Duration) string {
	if wait > time.Hour {
		return fmt.Sprintf("%d hours", int((wait+time.Hour-1)/time.Hour))
	}
	return fmt.Sprintf("%d min", int((wait+time.Minute-1)/time.Minute))
}

// --- Recent results ---

type cachedSearch struct {
	at       time.Time
	outcomes []sourceOutcome
}

// searchCache answers a repeated public search without scraping again. Only
// complete searches by the public are kept.
type searchCache struct {
	mu      sync.Mutex
	entries map[string]cachedSearch
}

var recentSearches = &searchCache{entries: make(map[string]cachedSearch)}

func cacheName(query string, international bool) string {
	if international {
		return query + " | international"
	}
	return query
}

func searchKey(query string) string { return strings.Join(strings.Fields(strings.ToLower(query)), " ") }

func (c *searchCache) get(query string, now time.Time) []sourceOutcome {
	c.mu.Lock()
	defer c.mu.Unlock()
	entry, ok := c.entries[searchKey(query)]
	if !ok || now.Sub(entry.at) >= searchCacheFor {
		return nil
	}
	return entry.outcomes
}

func (c *searchCache) put(query string, outcomes []sourceOutcome, now time.Time) {
	for _, outcome := range outcomes {
		if outcome.Status != "success" {
			return
		}
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	key := searchKey(query)
	delete(c.entries, key)
	for len(c.entries) >= maxCachedSearches {
		oldest := ""
		for name, entry := range c.entries {
			if oldest == "" || entry.at.Before(c.entries[oldest].at) {
				oldest = name
			}
		}
		delete(c.entries, oldest)
	}
	c.entries[key] = cachedSearch{at: now, outcomes: outcomes}
}
