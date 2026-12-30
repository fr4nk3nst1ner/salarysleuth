package main

import (
	"bytes"
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/url"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"time"
)

// Besides email, alerts can go to a Discord channel or to a browser. People
// give the addresses, so only those of the services themselves are accepted:
// anything else would let a visitor make this server call whatever they like.

const (
	maxAlertChannels   = 5
	maxChannelFailures = 5 // In a row, then the channel is removed.
	channelTimeout     = 15 * time.Second
	maxDiscordRoles    = 10
	channelDiscord     = "discord"
	channelPush        = "push"
)

// alertProgress is what one receiver was sent.
type alertProgress struct {
	SeenThrough time.Time `json:"seen_through"` // First-seen time of the newest job handled.
	NextAt      time.Time `json:"next_at"`      // Nothing before this.
	Failures    int       `json:"failures,omitempty"`
}

type alertChannel struct {
	ID        string    `json:"id"`
	Kind      string    `json:"kind"`
	Address   string    `json:"address"` // A secret: whoever has it can write there.
	CreatedAt time.Time `json:"created_at"`
	alertProgress
	// Where SeenThrough was, from just before a send until its result is known.
	Unsent time.Time `json:"unsent,omitzero"`
}

var (
	discordWebhook = regexp.MustCompile(`^https://discord\.com/api/webhooks/[0-9]{15,22}/[A-Za-z0-9_-]{40,120}$`)
	pushHost       = regexp.MustCompile(`^(?:fcm\.googleapis\.com|updates\.push\.services\.mozilla\.com|web\.push\.apple\.com|[a-z0-9-]+\.notify\.windows\.com)$`)
)

func pushAddress(text string) bool {
	u, err := url.Parse(text)
	return err == nil && len(text) <= 1000 && u.Scheme == "https" && u.User == nil && u.Fragment == "" &&
		pushHost.MatchString(u.Host) && len(u.Path) > 1 && u.String() == text
}

func channelFor(discord, push string) (alertChannel, error) {
	channel := alertChannel{Kind: channelDiscord, Address: strings.TrimSpace(discord), CreatedAt: time.Now()}
	if push != "" {
		channel.Kind, channel.Address = channelPush, push
		if !pushAddress(push) {
			return channel, emailRequestError{"This browser's notifications aren't supported", http.StatusBadRequest}
		}
	} else if !discordWebhook.MatchString(channel.Address) {
		return channel, emailRequestError{"Paste a webhook address from Discord. It starts with https://discord.com/api/webhooks/", http.StatusBadRequest}
	}
	sum := sha256.Sum256([]byte(channel.Address))
	channel.ID = hex.EncodeToString(sum[:8]) // The page works it out too, to know its own browser.
	return channel, nil
}

var errChannelGone = errors.New("the receiver no longer exists")

// Never follows a redirect, which could lead anywhere.
var channelClient = &http.Client{
	Timeout:       channelTimeout,
	Transport:     &http.Transport{TLSHandshakeTimeout: 10 * time.Second, MaxIdleConnsPerHost: 2, IdleConnTimeout: time.Minute},
	CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
}

// channelSender is replaced in tests.
var channelSender = sendToChannel

func sendToChannel(ctx context.Context, channel alertChannel, text string) error {
	ctx, cancel := context.WithTimeout(ctx, channelTimeout)
	defer cancel()
	var body []byte
	if channel.Kind == channelDiscord {
		body, _ = json.Marshal(map[string]interface{}{
			"content": text, "username": "SalarySleuth", "allowed_mentions": map[string]interface{}{"parse": []string{}},
		})
	}
	request, err := http.NewRequestWithContext(ctx, http.MethodPost, channel.Address, bytes.NewReader(body))
	if err != nil {
		return errors.New("bad address")
	}
	if channel.Kind == channelDiscord {
		request.Header.Set("Content-Type", "application/json")
	} else {
		// Without a body: the browser asks this site what is new.
		authorization, err := pushAuthorization(channel.Address, time.Now())
		if err != nil {
			return err
		}
		request.Header.Set("Authorization", authorization)
		request.Header.Set("TTL", "86400")
		request.Header.Set("Topic", "new-jobs") // A newer one replaces one not delivered yet.
	}
	reply, err := channelClient.Do(request)
	if err != nil {
		return errors.New("could not be reached") // The error itself holds the address.
	}
	defer reply.Body.Close()
	io.Copy(io.Discard, io.LimitReader(reply.Body, 4096))
	switch {
	case reply.StatusCode >= 200 && reply.StatusCode < 300:
		return nil
	case reply.StatusCode == http.StatusNotFound || reply.StatusCode == http.StatusGone:
		return errChannelGone
	}
	return fmt.Errorf("answered %d", reply.StatusCode)
}

// --- Browser notifications sign each request with the site's own key. ---

var (
	pushKeyMu     sync.Mutex
	pushKeyCached *ecdsa.PrivateKey
	pushKeyFolder string
)

func pushKeyFile() string { return filepath.Join(config.DataDir, "push_key.json") }

type storedPushKey struct {
	Key string `json:"key"`
}

func decodePushKey(data []byte) (*ecdsa.PrivateKey, error) {
	var stored storedPushKey
	if err := decodeStore(data, "key", &stored); err != nil {
		return nil, err
	}
	der, err := base64.StdEncoding.DecodeString(stored.Key)
	if err != nil {
		return nil, errStoreDamaged
	}
	return x509.ParseECPrivateKey(der)
}

// pushKey makes the key once. Browsers only accept messages signed with the
// one they subscribed to.
func pushKey() (*ecdsa.PrivateKey, error) {
	pushKeyMu.Lock()
	defer pushKeyMu.Unlock()
	if pushKeyCached != nil && pushKeyFolder == config.DataDir {
		return pushKeyCached, nil
	}
	var raw json.RawMessage
	var stored storedPushKey
	found, err := readStore(pushKeyFile(), "key", &stored)
	if err != nil {
		return nil, err
	}
	var key *ecdsa.PrivateKey
	if found {
		raw, _ = json.Marshal(stored)
		key, err = decodePushKey(raw)
	} else if key, err = ecdsa.GenerateKey(elliptic.P256(), rand.Reader); err == nil {
		var der []byte
		if der, err = x509.MarshalECPrivateKey(key); err == nil {
			raw, _ = json.Marshal(storedPushKey{base64.StdEncoding.EncodeToString(der)})
			err = writeStore(pushKeyFile(), raw)
		}
	}
	if err != nil {
		return nil, err
	}
	pushKeyCached, pushKeyFolder = key, config.DataDir
	return key, nil
}

func pushPublicKey(key *ecdsa.PrivateKey) (string, error) {
	public, err := key.PublicKey.ECDH()
	if err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(public.Bytes()), nil
}

// pushAuthorization is the header of RFC 8292.
func pushAuthorization(address string, now time.Time) (string, error) {
	key, err := pushKey()
	if err != nil {
		return "", errors.New("the key for notifications can't be read")
	}
	public, err := pushPublicKey(key)
	if err != nil {
		return "", err
	}
	u, err := url.Parse(address)
	if err != nil {
		return "", errors.New("bad address")
	}
	encode := base64.RawURLEncoding.EncodeToString
	claims, _ := json.Marshal(map[string]interface{}{"aud": u.Scheme + "://" + u.Host, "exp": now.Add(12 * time.Hour).Unix(), "sub": siteURL()})
	token := encode([]byte(`{"typ":"JWT","alg":"ES256"}`)) + "." + encode(claims)
	digest := sha256.Sum256([]byte(token))
	r, s, err := ecdsa.Sign(rand.Reader, key, digest[:])
	if err != nil {
		return "", err
	}
	signature := make([]byte, 64)
	r.FillBytes(signature[:32])
	s.FillBytes(signature[32:])
	return "vapid t=" + token + "." + encode(signature) + ", k=" + public, nil
}

// --- What is sent ---

// discordText keeps job text from being read as formatting.
func discordText(text string) string {
	var out strings.Builder
	for _, r := range strings.Join(strings.Fields(text), " ") {
		if strings.ContainsRune("\\*_~`|<>[]()#@:-", r) {
			out.WriteByte('\\')
		}
		out.WriteRune(r)
	}
	return out.String()
}

func discordMessage(alerts []alertRoles) string {
	const limit = 1900 // Discord takes 2000 characters.
	home := siteURL() + "/"
	total, shown := 0, 0
	for _, alert := range alerts {
		total += len(alert.roles)
	}
	text := fmt.Sprintf("**%s that match your alerts**\n", counted(total, "new job", "new jobs"))
	seen := make(map[string]bool)
	for _, alert := range alerts {
		for _, r := range alert.roles {
			job := r.jobs[0]
			if seen[job.ID] {
				total--
				continue
			}
			seen[job.ID] = true
			line := "\n**" + discordText(shorten(job.Title, 120)) + "** at " + discordText(shorten(job.Company, 80))
			if pay := plainPay(job.SalaryRange); pay != "" {
				line += ", " + discordText(shorten(pay, 60))
			}
			if u, err := url.Parse(job.URL); err == nil && u.Scheme == "https" && len(job.URL) < 300 && !strings.ContainsAny(job.URL, "<> \n") {
				line += "\n<" + job.URL + ">"
			}
			if shown < maxDiscordRoles && len([]rune(text+line)) < limit-100 {
				text += line
				shown++
			}
		}
	}
	if total > shown {
		text += fmt.Sprintf("\n\n%s more on the site", withCommas(total-shown))
	}
	return text + "\n<" + home + ">"
}

// --- Adding and sending ---

// addAlertChannel sends a first message, so a wrong address is found now.
func addAlertChannel(w http.ResponseWriter, r *http.Request, username string, channel alertChannel) {
	undo, wait, _ := publicUsage.take(time.Now(), append(addressRules("alert-channel-from", clientAddress(r), 10, 24*time.Hour),
		usageRule{"alert-channel:" + username, 10, 24 * time.Hour}, usageRule{"all:alert-channel", 200, 24 * time.Hour}))
	if wait > 0 {
		jsonError(w, fmt.Sprintf("Too many tries. Try again in %s.", waitText(wait)), http.StatusTooManyRequests)
		return
	}
	store, err := readJobStore()
	if err != nil {
		undo()
		storeError(w, "jobs", err)
		return
	}
	channel.SeenThrough = newestAnywhere(store) // Only jobs from now on.
	check := func(saved *UserEmailAlerts) error {
		for _, other := range saved.Channels {
			if other.ID == channel.ID {
				return emailRequestError{"Alerts already go there", http.StatusConflict}
			}
		}
		if len(saved.Channels) >= maxAlertChannels {
			return emailRequestError{fmt.Sprintf("Alerts can go to %d places at most. Remove one first.", maxAlertChannels), http.StatusConflict}
		}
		return nil
	}
	userStoreMu.RLock()
	emailAlertsMu.Lock()
	saved, err := readEmailAlertsUnsafe(username)
	emailAlertsMu.Unlock()
	userStoreMu.RUnlock()
	if err == nil {
		err = check(&saved)
	}
	if err != nil {
		undo()
		emailReply(w, saved, err)
		return
	}
	if err := channelSender(r.Context(), channel, "SalarySleuth job alerts will arrive here, at most once a day."); err != nil {
		log.Printf("New alert channel (%s) not added: %v", channel.Kind, err)
		jsonError(w, "A test message could not be delivered, so nothing was added. Check the address and try again.", http.StatusBadGateway)
		return
	}
	saved, err = changeEmailAlerts(username, func(saved *UserEmailAlerts) error {
		if err := check(saved); err != nil {
			return err
		}
		saved.Channels = append(saved.Channels, channel)
		return nil
	})
	emailReply(w, saved, err)
}

// sendUserChannelAlerts records each send first. One that a crash interrupted is
// sent again, so a message can come twice but is never lost.
func sendUserChannelAlerts(username string, lists alertLists, now time.Time) {
	userStoreMu.RLock()
	emailAlertsMu.Lock()
	saved, err := readEmailAlertsUnsafe(username)
	emailAlertsMu.Unlock()
	userStoreMu.RUnlock()
	if err != nil {
		return // The email part reports it.
	}
	for _, channel := range saved.Channels {
		if err := sendChannelAlert(username, channel.ID, lists, now); err != nil {
			log.Printf("Alert for %s by %s not sent: %v", username, channel.Kind, err)
		}
	}
}

func channelByID(saved *UserEmailAlerts, id string) *alertChannel {
	for i := range saved.Channels {
		if saved.Channels[i].ID == id {
			return &saved.Channels[i]
		}
	}
	return nil
}

func sendChannelAlert(username, id string, lists alertLists, now time.Time) error {
	var found []alertRoles
	var before alertChannel
	_, err := changeEmailAlerts(username, func(saved *UserEmailAlerts) error {
		channel := channelByID(saved, id)
		if channel != nil && !channel.Unsent.IsZero() {
			channel.SeenThrough, channel.NextAt, channel.Unsent = channel.Unsent, time.Time{}, time.Time{}
		}
		if channel == nil || len(saved.Alerts) == 0 || now.Before(channel.NextAt) || !lists.newest.After(channel.SeenThrough) {
			return errNothingDue
		}
		before = *channel
		found = lists.newFor(saved.Alerts, channel.SeenThrough)
		channel.SeenThrough = lists.newest
		if len(found) > 0 {
			channel.NextAt, channel.Unsent = now.Add(emailAlertGap), before.SeenThrough
			saved.Latest = latestAlert(found, now)
		}
		return nil
	})
	if errors.Is(err, errNothingDue) || errors.Is(err, errNoEmailAccount) || (err == nil && len(found) == 0) {
		return nil
	}
	if err != nil {
		return err
	}
	text := ""
	if before.Kind == channelDiscord {
		text = discordMessage(found)
	}
	sendErr := channelSender(context.Background(), before, text)
	if sendErr == nil {
		log.Printf("Sent %s alert to %s", before.Kind, username)
		_, err := changeEmailAlerts(username, func(saved *UserEmailAlerts) error {
			if channel := channelByID(saved, id); channel != nil {
				channel.Failures, channel.Unsent = 0, time.Time{}
			}
			return nil
		})
		return err
	}
	_, err = changeEmailAlerts(username, func(saved *UserEmailAlerts) error {
		channel := channelByID(saved, id)
		if channel == nil {
			return nil
		}
		channel.alertProgress = alertProgress{before.SeenThrough, now.Add(min(emailRetryAfter<<min(before.Failures, 5), 24*time.Hour)), before.Failures + 1}
		channel.Unsent = time.Time{}
		if channel.Failures >= maxChannelFailures || errors.Is(sendErr, errChannelGone) {
			kept := []alertChannel{}
			for _, other := range saved.Channels {
				if other.ID != id {
					kept = append(kept, other)
				}
			}
			saved.Channels = kept
			log.Printf("Alerts for %s no longer go to %s", username, before.Kind)
		}
		return nil
	})
	return errors.Join(sendErr, err)
}

// recentAlert is what a browser shows when it is woken.
type recentAlert struct {
	Title string    `json:"title"`
	Text  string    `json:"text"`
	Link  string    `json:"link"`
	At    time.Time `json:"at"`
}

func latestAlert(found []alertRoles, now time.Time) *recentAlert {
	total, names := 0, []string{}
	for _, alert := range found {
		total += len(alert.roles)
		names = append(names, alert.name)
	}
	latest := &recentAlert{Title: counted(total, "new job", "new jobs"), Text: shorten(strings.Join(names, "; "), 200), Link: "/", At: now}
	if total == 1 {
		job := found[0].roles[0].jobs[0]
		latest.Text = shorten(job.Title+" at "+job.Company, 200)
	}
	if found[0].link != "" {
		latest.Link += "#" + found[0].link
	}
	return latest
}

// handleLatestAlert answers the browser's own worker, for the person signed in.
func handleLatestAlert(w http.ResponseWriter, r *http.Request) {
	userStoreMu.RLock()
	emailAlertsMu.Lock()
	saved, err := readEmailAlertsUnsafe(requestUser(r).Username)
	emailAlertsMu.Unlock()
	userStoreMu.RUnlock()
	if err != nil || saved.Latest == nil {
		jsonError(w, "No alerts yet", http.StatusNotFound)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	json.NewEncoder(w).Encode(saved.Latest)
}

func handleWorker(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "text/javascript; charset=utf-8")
	w.Header().Set("Cache-Control", "no-cache")
	io.WriteString(w, pageFile("worker.js"))
}

func handleManifest(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/manifest+json")
	w.Header().Set("Cache-Control", "public, max-age=86400")
	io.WriteString(w, `{"name":"SalarySleuth","short_name":"SalarySleuth","start_url":"/","display":"standalone","background_color":"#1d2021","theme_color":"#1d2021"}`)
}
