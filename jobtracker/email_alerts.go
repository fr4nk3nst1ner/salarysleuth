package main

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"html"
	"log"
	"math/big"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"
)

const (
	maxEmailAlerts    = 10
	emailCodeLifetime = 30 * time.Minute
	emailCodeTries    = 5
	emailAlertGap     = 20 * time.Hour   // At most one email a day.
	emailRetryAfter   = time.Hour        // After a failed send; doubles each time, up to a day.
	maxEmailRefusals  = 5                // Then the address must be confirmed again.
	emailSettleTime   = 30 * time.Minute // Posted pay is read after a scan saves its jobs.
	emailDailyLimit   = 200              // For the whole site.
	allEmails         = "all:email"
)

type EmailAlert struct {
	ID        string     `json:"id"`
	List      string     `json:"list,omitempty"` // A ready-made list; otherwise the security list.
	Name      string     `json:"name"`
	Filter    ListFilter `json:"filter"`
	CreatedAt time.Time  `json:"created_at"`
}

// UserEmailAlerts is one account's file in email_alerts/.
type UserEmailAlerts struct {
	AccountCreatedAt time.Time      `json:"account_created_at"` // A new account with an old name starts over.
	Address          string         `json:"address,omitempty"`  // Confirmed by its owner.
	Pending          string         `json:"pending,omitempty"`  // Waiting for the code.
	Code             string         `json:"code,omitempty"`
	CodeExpires      time.Time      `json:"code_expires"`
	CodeTries        int            `json:"code_tries,omitempty"`
	StopToken        string         `json:"stop_token,omitempty"` // In unsubscribe links.
	Alerts           []EmailAlert   `json:"alerts"`
	Refusals         int            `json:"refusals,omitempty"` // In a row, of this address.
	alertProgress                   // Of the email.
	Channels         []alertChannel `json:"channels,omitempty"`
}

// Lock order: userStoreMu, then emailAlertsMu. Never hold either while sending.
var emailAlertsMu sync.Mutex

func emailAlertsDir() string { return filepath.Join(config.DataDir, "email_alerts") }
func userEmailAlertsFile(username string) string {
	return filepath.Join(emailAlertsDir(), username+".json")
}

var errNoEmailAccount = errors.New("account no longer active")

func readEmailAlertsUnsafe(username string) (UserEmailAlerts, error) {
	created, exists := accountIdentityUnsafe(username)
	if !exists {
		return UserEmailAlerts{}, errNoEmailAccount
	}
	var saved UserEmailAlerts
	if _, err := readStore(userEmailAlertsFile(username), "alerts", &saved); err != nil {
		return saved, err
	}
	if !saved.AccountCreatedAt.Equal(created) {
		saved = UserEmailAlerts{AccountCreatedAt: created}
	}
	if saved.Alerts == nil {
		saved.Alerts = []EmailAlert{}
	}
	return saved, nil
}

// changeEmailAlerts saves what change returns nil for. The caller holds no lock.
func changeEmailAlerts(username string, change func(*UserEmailAlerts) error) (UserEmailAlerts, error) {
	userStoreMu.RLock()
	defer userStoreMu.RUnlock()
	return changeEmailAlertsUnsafe(username, change)
}

func changeEmailAlertsUnsafe(username string, change func(*UserEmailAlerts) error) (UserEmailAlerts, error) {
	emailAlertsMu.Lock()
	defer emailAlertsMu.Unlock()
	saved, err := readEmailAlertsUnsafe(username)
	if err != nil {
		return saved, err
	}
	if err := change(&saved); err != nil {
		return saved, err
	}
	data, err := json.MarshalIndent(saved, "", "  ")
	if err != nil {
		return saved, err
	}
	return saved, writeStore(userEmailAlertsFile(username), data)
}

func randomHex(bytes int) (string, error) {
	b := make([]byte, bytes)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return hex.EncodeToString(b), nil
}

type emailRequestError struct {
	message string
	status  int
}

func (e emailRequestError) Error() string { return e.message }

func emailReply(w http.ResponseWriter, saved UserEmailAlerts, err error) {
	var refused emailRequestError
	switch {
	case errors.As(err, &refused):
		jsonError(w, refused.message, refused.status)
		return
	case errors.Is(err, errNoEmailAccount):
		jsonError(w, "Account no longer active", http.StatusUnauthorized)
		return
	case err != nil:
		storeError(w, "email alerts", err)
		return
	}
	// Their addresses are secrets and stay here.
	channels := []map[string]interface{}{}
	for _, channel := range saved.Channels {
		channels = append(channels, map[string]interface{}{"id": channel.ID, "kind": channel.Kind, "created_at": channel.CreatedAt, "failing": channel.Failures > 0})
	}
	key := ""
	if push, err := pushKey(); err != nil {
		log.Printf("Browser notifications unavailable: %v", err)
	} else {
		key, _ = pushPublicKey(push)
	}
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(map[string]interface{}{
		"address": saved.Address, "pending": saved.Pending, "alerts": saved.Alerts, "channels": channels, "push_key": key, "email": emailEnabled(),
	})
}

// alertsEnabled: every way of sending needs the site's address for its links.
func alertsEnabled() bool { return siteURL() != "" }

// handleEmailAlerts lists, adds and removes alerts, and sets where they go.
func handleEmailAlerts(w http.ResponseWriter, r *http.Request) {
	username := requestUser(r).Username
	if !alertsEnabled() {
		jsonError(w, "Alerts are not set up on this site", http.StatusNotFound)
		return
	}
	var req struct {
		Address string      `json:"address"`
		Code    string      `json:"code"`
		Filter  *ListFilter `json:"filter"`
		List    string      `json:"list"`
		ID      string      `json:"id"`
		Channel string      `json:"channel"`
		Discord string      `json:"discord"`
		Push    string      `json:"push"`
		Old     string      `json:"replaces"` // This browser's address before.
	}
	if r.Method != http.MethodGet {
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			jsonError(w, "Invalid request", http.StatusBadRequest)
			return
		}
	}
	change := func(edit func(*UserEmailAlerts) error) {
		if !lockRequestAccount(w, r) {
			return
		}
		defer userStoreMu.RUnlock()
		saved, err := changeEmailAlertsUnsafe(username, edit)
		emailReply(w, saved, err)
	}
	switch {
	case r.Method == http.MethodGet:
		userStoreMu.RLock()
		emailAlertsMu.Lock()
		saved, err := readEmailAlertsUnsafe(username)
		emailAlertsMu.Unlock()
		userStoreMu.RUnlock()
		emailReply(w, saved, err)
	case r.Method == http.MethodPost && req.Filter != nil:
		cfg, err := LoadConfig()
		if err != nil {
			jsonError(w, "Configuration invalid; check config.yaml", http.StatusServiceUnavailable)
			return
		}
		store, err := readJobStore()
		if err != nil {
			storeError(w, "jobs", err)
			return
		}
		if req.List != "" && !slices.ContainsFunc(readyLists, func(l readyList) bool { return l.ID == req.List }) {
			jsonError(w, "No such list", http.StatusBadRequest)
			return
		}
		filter, newest := req.Filter.shortened(), newestAnywhere(store)
		change(func(saved *UserEmailAlerts) error { return saved.add(req.List, filter, cfg, newest) })
	case r.Method == http.MethodPost && (req.Discord != "" || req.Push != ""):
		channel, err := channelFor(req.Discord, req.Push)
		if err != nil {
			emailReply(w, UserEmailAlerts{}, err)
			return
		}
		addAlertChannel(w, r, username, channel, req.Old)
	case r.Method == http.MethodPost && !emailEnabled():
		jsonError(w, "Email is not set up on this site", http.StatusNotFound)
	case r.Method == http.MethodPost && req.Code != "":
		if !lockRequestAccount(w, r) {
			return
		}
		defer userStoreMu.RUnlock()
		saved, err := confirmEmailCode(username, req.Code)
		emailReply(w, saved, err)
	case r.Method == http.MethodPost:
		sendEmailCode(w, r, username, req.Address)
	case r.Method == http.MethodDelete:
		change(func(saved *UserEmailAlerts) error {
			kept := []EmailAlert{}
			for _, alert := range saved.Alerts {
				if alert.ID != req.ID {
					kept = append(kept, alert)
				}
			}
			saved.Alerts = kept
			saved.Channels = slices.DeleteFunc(saved.Channels, func(c alertChannel) bool { return c.ID == req.Channel })
			return nil
		})
	default:
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
	}
}

func (saved *UserEmailAlerts) add(list string, filter ListFilter, cfg *AppConfig, newest time.Time) error {
	for _, alert := range saved.Alerts {
		if alert.List == list && alert.Filter == filter {
			return emailRequestError{"You already have an alert for these filters", http.StatusConflict}
		}
	}
	if len(saved.Alerts) >= maxEmailAlerts {
		return emailRequestError{fmt.Sprintf("You can have up to %d alerts. Remove one first.", maxEmailAlerts), http.StatusConflict}
	}
	if len(saved.Alerts) == 0 {
		saved.SeenThrough = newest // Only jobs from now on.
		for i := range saved.Channels {
			saved.Channels[i].SeenThrough = newest
		}
	}
	name := filter.name(cfg)
	if i := slices.IndexFunc(readyLists, func(l readyList) bool { return l.ID == list }); i >= 0 {
		plain := filter
		plain.Excluded = false // The rule for security jobs means nothing there.
		if name = readyLists[i].Name; plain != (ListFilter{}) {
			name += ": " + plain.name(cfg)
		}
	}
	saved.Alerts = append(saved.Alerts, EmailAlert{ID: generateEntryID(), List: list, Name: name, Filter: filter, CreatedAt: time.Now()})
	return nil
}

func newestFirstSeen(jobs []Job) (newest time.Time) {
	for _, job := range jobs {
		if job.FirstSeen.After(newest) {
			newest = job.FirstSeen
		}
	}
	return newest
}

// newestAnywhere covers the ready-made lists too, which are read after the
// security list.
func newestAnywhere(main JobStore) time.Time {
	newest := newestFirstSeen(main.Jobs)
	for _, list := range readyLists {
		if store, _, err := list.read(); err == nil {
			if seen := newestFirstSeen(store.Jobs); seen.After(newest) {
				newest = seen
			}
		}
	}
	return newest
}

// alertLists holds the jobs alerts look through, by list.
type alertLists struct {
	jobs   map[string][]TaggedJob
	newest time.Time
}

func (l alertLists) newFor(alerts []EmailAlert, since time.Time) (found []alertRoles) {
	for _, alert := range alerts {
		if roles := newRoles(l.jobs[alert.List], alert.Filter, since); len(roles) > 0 {
			link := alert.Filter.link()
			if alert.List != "" {
				values, _ := url.ParseQuery(link)
				values.Del("excluded")
				values.Set("list", alert.List)
				link = values.Encode()
			}
			found = append(found, alertRoles{alert.Name, link, roles})
		}
	}
	return found
}

// mailbox is the same for the spellings of an address that share one inbox.
func mailbox(address string) string {
	name, domain, _ := strings.Cut(strings.ToLower(address), "@")
	name, _, _ = strings.Cut(name, "+")
	if domain == "gmail.com" || domain == "googlemail.com" {
		name, domain = strings.ReplaceAll(name, ".", ""), "gmail.com"
	}
	return name + "@" + domain
}

// sendEmailCode mails a code to an address, which gets nothing else until its
// owner enters it. The limits stop this from bothering strangers.
func sendEmailCode(w http.ResponseWriter, r *http.Request, username, text string) {
	address, ok := emailAddress(text)
	if !ok {
		jsonError(w, "Enter an email address, such as you@example.com", http.StatusBadRequest)
		return
	}
	undo, wait, blocked := publicUsage.take(time.Now(), append(addressRules("email-code-from", clientAddress(r), 8, 24*time.Hour), []usageRule{
		{"email-code:" + username, 5, 24 * time.Hour},
		{"email-code-to:" + mailbox(address), 3, 24 * time.Hour},
		{"all:email-code", 60, 24 * time.Hour},
		{allEmails, emailDailyLimit, 24 * time.Hour},
	}...))
	if wait > 0 {
		log.Printf("Email code not sent: limit %s", strings.SplitN(blocked, ":", 2)[0])
		jsonError(w, fmt.Sprintf("Too many codes sent. Try again in %s.", waitText(wait)), http.StatusTooManyRequests)
		return
	}
	number, err := rand.Int(rand.Reader, big.NewInt(1000000))
	if err != nil {
		undo()
		jsonError(w, "Internal error", http.StatusInternalServerError)
		return
	}
	code := fmt.Sprintf("%06d", number)
	saved, err := changeEmailAlerts(username, func(saved *UserEmailAlerts) error {
		saved.Pending, saved.Code, saved.CodeExpires, saved.CodeTries = address, code, time.Now().Add(emailCodeLifetime), 0
		return nil
	})
	if err != nil {
		undo()
		emailReply(w, saved, err)
		return
	}
	message := fmt.Sprintf("Your code is %s\n\nEnter it at %s to get job alerts at this address. It works for %d minutes.\n\nIf you didn't ask for this, ignore this email and you won't get any more.\n",
		code, siteURL(), int(emailCodeLifetime/time.Minute))
	if err := emailSender(r.Context(), emailMessage{to: address, subject: "Your SalarySleuth code: " + code, text: message}); err != nil {
		log.Printf("Email code not sent: %v", err)
		jsonError(w, "The code could not be sent. Check the address, or try again later.", http.StatusBadGateway)
		return
	}
	emailReply(w, saved, nil)
}

// confirmEmailCode counts a wrong try even though it is refused.
func confirmEmailCode(username, code string) (UserEmailAlerts, error) {
	stopToken, err := randomHex(24)
	if err != nil {
		return UserEmailAlerts{}, err
	}
	refused := ""
	saved, err := changeEmailAlertsUnsafe(username, func(saved *UserEmailAlerts) error {
		switch {
		case saved.Pending == "" || saved.Code == "" || time.Now().After(saved.CodeExpires) || saved.CodeTries >= emailCodeTries:
			refused = "This code no longer works. Ask for a new one."
		case subtle.ConstantTimeCompare([]byte(strings.TrimSpace(code)), []byte(saved.Code)) != 1:
			saved.CodeTries++
			refused = "That isn't the code in the email. Check it and try again."
		default:
			if saved.StopToken == "" || saved.Address != saved.Pending {
				saved.StopToken = stopToken // Otherwise links in earlier emails keep working.
			}
			saved.Address, saved.Pending, saved.Code, saved.CodeTries = saved.Pending, "", "", 0
			saved.Failures, saved.Refusals = 0, 0
		}
		return nil
	})
	if err == nil && refused != "" {
		err = emailRequestError{refused, http.StatusBadRequest}
	}
	return saved, err
}

// handleStopEmail works without signing in. Opening the link only asks, because
// mail scanners open links too; mail apps send the POST themselves.
func handleStopEmail(w http.ResponseWriter, r *http.Request) {
	username, token := r.URL.Query().Get("u"), r.URL.Query().Get("t")
	page := func(status int, title, body string) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Header().Set("Referrer-Policy", "no-referrer")
		w.WriteHeader(status)
		fmt.Fprintf(w, `<!DOCTYPE html><html lang="en"><head><meta charset="utf-8"><meta name="viewport" content="width=device-width"><title>%s</title></head>
<body style="background:#1d2021;color:#e6dfd0;font-family:sans-serif;max-width:32rem;margin:4rem auto;padding:0 1rem"><h1 style="font-size:1.4rem">%s</h1>%s</body></html>`, title, title, body)
	}
	expired := func() {
		page(http.StatusNotFound, "This link no longer works", `<p>These emails may already be off. You can check under Alerts on the site.</p>`)
	}
	if !isValidUsername(username) || len(token) < 32 {
		expired()
		return
	}
	matches := func(saved UserEmailAlerts) bool {
		return saved.StopToken != "" && subtle.ConstantTimeCompare([]byte(token), []byte(saved.StopToken)) == 1
	}
	if r.Method != http.MethodPost {
		userStoreMu.RLock()
		emailAlertsMu.Lock()
		saved, err := readEmailAlertsUnsafe(username)
		emailAlertsMu.Unlock()
		userStoreMu.RUnlock()
		if err != nil || !matches(saved) {
			expired()
			return
		}
		page(http.StatusOK, "Stop job alert emails?", fmt.Sprintf(`<p>Emails to %s will stop.</p><form method="post"><button style="padding:.7rem 1.2rem;font-size:1rem">Stop these emails</button></form>`, html.EscapeString(saved.Address)))
		return
	}
	_, err := changeEmailAlerts(username, func(saved *UserEmailAlerts) error {
		if !matches(*saved) {
			return emailRequestError{"", http.StatusNotFound}
		}
		stopped := UserEmailAlerts{AccountCreatedAt: saved.AccountCreatedAt, Alerts: []EmailAlert{}}
		if len(saved.Channels) > 0 {
			stopped.Alerts, stopped.Channels, stopped.SeenThrough = saved.Alerts, saved.Channels, saved.SeenThrough
		}
		*saved = stopped
		return nil
	})
	var refused emailRequestError
	switch {
	case errors.As(err, &refused) || errors.Is(err, errNoEmailAccount):
		expired()
	case err != nil:
		log.Printf("Storage error (email alerts): %v", err)
		page(http.StatusInternalServerError, "That didn't work", `<p>Your emails are still on. Please try the link again later.</p>`)
	default:
		page(http.StatusOK, "Emails stopped", `<p>You won't get any more job alerts by email. You can set them up again under Alerts on the site.</p>`)
	}
}

func startEmailAlerts() {
	if !alertsEnabled() {
		log.Print("Job alerts: off (set WEB_SITE_URL to turn them on)")
		return
	}
	log.Printf("Job alerts: on; by email: %t (needs SMTP_HOST and SMTP_FROM)", emailEnabled())
	go func() {
		for range time.Tick(5 * time.Minute) {
			sendEmailAlerts(time.Now())
		}
	}()
}

// sendEmailAlerts sends each account its new jobs, at most once a day.
func sendEmailAlerts(now time.Time) {
	entries, err := os.ReadDir(emailAlertsDir())
	if err != nil || len(entries) == 0 {
		return
	}
	store, err := readJobStore()
	if err != nil {
		log.Printf("Email alerts not sent: %v", err)
		return
	}
	// What was sent is recorded up to the newest job, so both must come from the
	// same copy of each list.
	jobs, newest := map[string][]Job{"": store.Jobs}, newestFirstSeen(store.Jobs)
	for _, list := range readyLists {
		ready, _, err := list.read()
		if err != nil {
			log.Printf("Alerts not sent: %s list: %v", list.Name, err)
			return // Going on would skip its new jobs for good.
		}
		jobs[list.ID] = ready.Jobs
		if seen := newestFirstSeen(ready.Jobs); seen.After(newest) {
			newest = seen
		}
	}
	if now.Sub(newest) < emailSettleTime {
		return
	}
	cfg, err := LoadConfig()
	if err != nil {
		log.Printf("Email alerts not sent: %v", err)
		return
	}
	lists := alertLists{newest: newest}
	for _, entry := range entries {
		username, isJSON := strings.CutSuffix(entry.Name(), ".json")
		if !isJSON || !isValidUsername(username) {
			continue
		}
		if lists.jobs == nil {
			lists.jobs = make(map[string][]TaggedJob)
			for id := range jobs {
				lists.jobs[id] = dropRepeats(TagJobs(jobs[id], cfg))
			}
		}
		if emailEnabled() {
			if err := sendUserEmailAlert(username, lists, now); err != nil {
				log.Printf("Email alert for %s not sent: %v", username, err)
			}
		}
		sendUserChannelAlerts(username, lists, now)
	}
}

var errNothingDue = errors.New("nothing due")

func sendUserEmailAlert(username string, lists alertLists, now time.Time) error {
	newest := lists.newest
	// Record the email before sending it, so a failed save can't repeat it.
	var found []alertRoles
	var before UserEmailAlerts
	saved, err := changeEmailAlerts(username, func(saved *UserEmailAlerts) error {
		if saved.Address == "" || len(saved.Alerts) == 0 || now.Before(saved.NextAt) || !newest.After(saved.SeenThrough) {
			return errNothingDue
		}
		before = *saved
		found = lists.newFor(saved.Alerts, saved.SeenThrough)
		saved.SeenThrough = newest
		if len(found) > 0 {
			saved.NextAt = now.Add(emailAlertGap)
		}
		return nil
	})
	if errors.Is(err, errNothingDue) || errors.Is(err, errNoEmailAccount) || (err == nil && len(found) == 0) {
		return nil
	}
	if err != nil {
		return err
	}
	stop := siteURL() + "/email/stop?" + url.Values{"u": {username}, "t": {saved.StopToken}}.Encode()
	undo, wait, _ := publicUsage.take(now, []usageRule{{allEmails, emailDailyLimit, 24 * time.Hour}})
	if wait > 0 {
		err = errors.New("the site's daily email limit is reached")
	} else {
		if err = emailSender(context.Background(), alertEmail(saved.Address, stop, found)); err != nil {
			undo() // Failed tries must not use up everyone's emails.
		}
	}
	if err == nil {
		if before.Failures > 0 {
			changeEmailAlerts(username, func(current *UserEmailAlerts) error { current.Failures, current.Refusals = 0, 0; return nil })
		}
		log.Printf("Sent email alert to %s", username)
		return nil
	}
	if _, undoErr := changeEmailAlerts(username, func(current *UserEmailAlerts) error {
		if current.SeenThrough.Equal(newest) {
			pause := emailRetryAfter << min(before.Failures, 5)
			current.SeenThrough, current.NextAt = before.SeenThrough, now.Add(min(pause, 24*time.Hour))
			current.Failures = before.Failures + 1
			if current.Refusals = 0; errors.Is(err, errRecipientRefused) {
				current.Refusals = before.Refusals + 1
			}
			if current.Refusals >= maxEmailRefusals {
				current.Address = ""
			}
		}
		return nil
	}); undoErr != nil {
		log.Printf("Email alert for %s can't be retried: %v", username, undoErr)
	}
	return err
}
