package main

import (
	"context"
	"crypto/ecdsa"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"math/big"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"
)

const testWebhook = "https://discord.com/api/webhooks/123456789012345678/made-up-made-up-made-up-made-up-made-up-made-up"
const testPush = "https://fcm.googleapis.com/fcm/send/made-up:address"

type sentToChannel struct {
	channel alertChannel
	text    string
}

func channelFixture(t *testing.T) *[]sentToChannel {
	t.Helper()
	emailFixture(t)
	t.Setenv("SMTP_HOST", "") // The channels must work without email.
	sent := &[]sentToChannel{}
	previous := channelSender
	channelSender = func(_ context.Context, channel alertChannel, text string) error {
		*sent = append(*sent, sentToChannel{channel, text})
		return nil
	}
	t.Cleanup(func() { channelSender = previous })
	return sent
}

func TestOnlyServiceAddressesAreAccepted(t *testing.T) {
	for _, bad := range []string{"", "none", "http://discord.com" + testWebhook[19:], strings.Replace(testWebhook, "discord.com", "discord.com.evil.test", 1), strings.Replace(testWebhook, "discord.com", "evil.test/discord.com", 1),
		strings.Replace(testWebhook, "discord.com", "me@evil.test", 1), strings.Replace(testWebhook, "discord.com", "discord.com:8080", 1), testWebhook + "?wait=true", testWebhook + "/../../../users/@me", testWebhook + "\n", "https://discord.com/api/webhooks/1/x", "http://169.254.169.254/latest"} {
		if channel, err := channelFor(bad, ""); err == nil && channel.Address != testWebhook {
			t.Errorf("Discord accepted %q", bad)
		}
	}
	for _, bad := range []string{"http://fcm.googleapis.com/x", "https://fcm.googleapis.com", "https://fcm.googleapis.com:8443/x", "https://fcm.googleapis.com@evil.test/x", "https://user@fcm.googleapis.com/x", "https://evil.test/fcm.googleapis.com",
		"https://fcm.googleapis.com.evil.test/x", "https://a.b.notify.windows.com/x", "https://localhost/x", "https://127.0.0.1/x", "https://fcm.googleapis.com/x#y", "//fcm.googleapis.com/x", "https://fcm.googleapis.com/" + strings.Repeat("x", 1000)} {
		if _, err := channelFor("", bad); err == nil {
			t.Errorf("push accepted %q", bad)
		}
	}
	for _, good := range []string{testPush, "https://updates.push.services.mozilla.com/wpush/v2/abc", "https://web.push.apple.com/abc", "https://wns2-by3p.notify.windows.com/w/?token=a%2fb"} {
		if _, err := channelFor("", good); err != nil {
			t.Errorf("push refused %q", good)
		}
	}
}

func TestChannelClientNeverFollowsRedirects(t *testing.T) {
	called := false
	target := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { called = true }))
	defer target.Close()
	server := httptest.NewServer(http.RedirectHandler(target.URL, http.StatusTemporaryRedirect))
	defer server.Close()
	err := sendToChannel(context.Background(), alertChannel{Kind: channelDiscord, Address: server.URL + "/secret"}, "x")
	if err == nil || called {
		t.Fatalf("followed a redirect: %v", err)
	}
	server.Close()
	for status, counts := range map[int]bool{401: true, 403: true, 429: false, 500: false} {
		answer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(status) }))
		if err := sendToChannel(context.Background(), alertChannel{Kind: channelDiscord, Address: answer.URL}, "x"); err == nil || errors.Is(err, errChannelRefused) != counts {
			t.Errorf("%d: %v", status, err)
		}
		answer.Close()
	}
	if err := sendToChannel(context.Background(), alertChannel{Kind: channelDiscord, Address: server.URL + "/secret"}, "x"); err == nil || strings.Contains(err.Error(), "secret") {
		t.Fatalf("the error holds the address: %v", err)
	}
}

func TestPushRequestsAreSigned(t *testing.T) {
	channelFixture(t)
	header, err := pushAuthorization(testPush, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	token, public, _ := strings.Cut(strings.TrimPrefix(header, "vapid t="), ", k=")
	parts := strings.Split(token, ".")
	signature, _ := base64.RawURLEncoding.DecodeString(parts[2])
	point, _ := base64.RawURLEncoding.DecodeString(public)
	key := must(pushKey())
	digest := sha256.Sum256([]byte(parts[0] + "." + parts[1]))
	if len(point) != 65 || len(signature) != 64 || !ecdsa.Verify(&key.PublicKey, digest[:], new(big.Int).SetBytes(signature[:32]), new(big.Int).SetBytes(signature[32:])) {
		t.Fatal("the signature is wrong")
	}
	claims, _ := base64.RawURLEncoding.DecodeString(parts[1])
	if !strings.Contains(string(claims), `"aud":"https://fcm.googleapis.com"`) || !strings.Contains(string(claims), `"sub":"https://jobs.example.com"`) {
		t.Errorf("claims %s", claims)
	}
	pushKeyCached = nil
	if again := must(pushKey()); !again.Equal(key) {
		t.Error("a restart changed the key")
	}
	if info, _ := os.Stat(pushKeyFile()); info.Mode().Perm() != 0600 {
		t.Error("others can read the key")
	}
}

func TestChannelAlerts(t *testing.T) {
	sent := channelFixture(t)
	start := time.Now().Add(-20 * 24 * time.Hour)
	job := func(id, title string, seen time.Time) Job {
		return Job{ID: id, Company: "Acme", Title: title, Location: "Austin, TX", SalaryRange: "$150,000 - $200,000", URL: "https://example.com/" + id, Source: "lever", FirstSeen: seen, LastSeen: seen}
	}
	lists := func(main, devops []Job) {
		t.Helper()
		saveJobs(t, main...)
		if err := readyLists[1].save(JobStore{Jobs: devops}); err != nil {
			t.Fatal(err)
		}
	}
	main, devops := []Job{job("old", "Red Teamer", start)}, []Job{job("old2", "DevOps Engineer", start.Add(time.Minute))}
	lists(main, devops)
	member := signedIn("public", "192.0.2.1")
	if code, reply := emailCall(member, "POST", `{"address":"me@example.com"}`); code != 404 {
		t.Fatal("offered email without a mail service", code, reply)
	}
	for _, body := range []string{`{"filter":{"q":"tester"}}`, `{"list":"devops","filter":{"excluded":true}}`, `{"discord":"` + testWebhook + `"}`, `{"push":"` + testPush + `"}`} {
		if code, reply := emailCall(member, "POST", body); code != 200 {
			t.Fatal(body, code, reply)
		} else if text, _ := json.Marshal(reply); strings.Contains(string(text), "made-up") {
			t.Fatal("the reply holds a secret address")
		}
	}
	if code, _ := emailCall(member, "POST", `{"discord":"`+testWebhook+`"}`); code != 409 {
		t.Error("same channel twice", code)
	}
	if code, _ := emailCall(member, "POST", `{"list":"nothing","filter":{}}`); code != 400 {
		t.Error("unknown list", code)
	}
	if len(*sent) != 2 {
		t.Fatalf("%d test messages", len(*sent))
	}
	*sent = nil
	day := start.Add(24 * time.Hour)
	main = append(main, job("a", "Penetration *Tester* @everyone", day))
	devops = append(devops, job("b", "SRE", day.Add(5*time.Minute)))
	lists(main, devops)
	sendEmailAlerts(day.Add(time.Hour))
	if len(*sent) != 2 || (*sent)[1].text != "" {
		t.Fatalf("%+v", *sent)
	}
	text := (*sent)[0].text
	if !strings.Contains(text, "2 new jobs") || !strings.Contains(text, `Penetration \*Tester\* \@everyone`) || !strings.Contains(text, "<https://example.com/b>") || strings.Contains(text, "old") {
		t.Error(text)
	}
	latestAt := func(address string) (int, map[string]interface{}) {
		return (&visitor{address: "192.0.2.9"}).call(handleLatestAlert, "POST", "/api/alerts/latest", `{"address":"`+address+`"}`)
	}
	if code, _ := latestAt(testPush + "x"); code != 404 {
		t.Error("an unknown browser got an answer", code)
	}
	if code, _ := latestAt(testWebhook); code != 400 {
		t.Error("a webhook got an answer", code)
	}
	if code, latest := latestAt(testPush); code != 200 || latest["title"] != "2 new jobs" || latest["link"] != "/#q=tester" {
		t.Error(code, latest)
	}
	sendEmailAlerts(day.Add(2 * time.Hour))
	if len(*sent) != 2 {
		t.Fatal("sent the same jobs again")
	}

	// A crash between recording and sending: it comes once more, not never.
	*sent = nil
	day = day.Add(48 * time.Hour)
	main = append(main, job("c", "Lead Tester", day))
	lists(main, devops)
	working := channelSender
	channelSender = func(context.Context, alertChannel, string) error { panic("crash") }
	func() {
		defer func() { recover() }()
		sendEmailAlerts(day.Add(time.Hour))
	}()
	channelSender = working
	sendEmailAlerts(day.Add(2 * time.Hour))
	sendEmailAlerts(day.Add(3 * time.Hour))
	if len(*sent) != 2 || !strings.Contains((*sent)[0].text, "Lead Tester") {
		t.Fatalf("after a crash: %+v", *sent)
	}

	// Failures are tried again later, then the channel is dropped; one that is gone goes at once.
	day = day.Add(48 * time.Hour)
	main = append(main, job("d", "Principal Tester", day))
	lists(main, devops)
	tries := 0
	channelSender = func(_ context.Context, channel alertChannel, _ string) error {
		if channel.Kind == channelPush {
			return errChannelGone
		}
		tries++
		return errors.New("down")
	}
	for hour := 1; hour < 200; hour++ {
		sendEmailAlerts(day.Add(time.Duration(hour) * time.Hour))
	}
	if _, reply := emailCall(member, "GET", ""); tries < 8 || len(reply["channels"].([]interface{})) != 1 {
		t.Errorf("a long outage: %d tries, %v", tries, reply)
	}
	tries = 0
	channelSender = func(context.Context, alertChannel, string) error {
		tries++
		return errChannelRefused
	}
	for hour := 200; hour < 400; hour++ {
		sendEmailAlerts(day.Add(time.Duration(hour) * time.Hour))
	}
	if _, reply := emailCall(member, "GET", ""); tries != maxChannelRefusals || len(reply["channels"].([]interface{})) != 0 || len(reply["alerts"].([]interface{})) != 2 {
		t.Errorf("%d tries, %v", tries, reply)
	}
}

func TestDiscordMessagesFit(t *testing.T) {
	var roles []role
	for i := range 40 {
		roles = append(roles, role{jobs: []Job{{ID: string(rune('a' + i)), Title: strings.Repeat("*", 300), Company: strings.Repeat("界", 200), SalaryRange: "$1", URL: "https://example.com/" + strings.Repeat("x", 250)}}})
	}
	text := discordMessage([]alertRoles{{"All", "", roles}, {"Again", "", roles}})
	if len([]rune(text)) > 2000 || !strings.Contains(text, "more on the site") {
		t.Errorf("%d characters: %s", len([]rune(text)), text)
	}
}

func TestRolesCountOnceAcrossAlerts(t *testing.T) {
	same := []role{{jobs: []Job{{ID: "one", Title: "Tester", Company: "Acme"}}}}
	found := []alertRoles{{"All", "", same}, {"Remote", "", same}}
	if text := discordMessage(found); !strings.Contains(text, "1 new job that") || strings.Contains(text, "more on the site") {
		t.Error(text)
	}
	if latest := latestAlert(found, time.Now()); latest.Title != "1 new job" || latest.Text != "Tester at Acme" {
		t.Errorf("%+v", latest)
	}
}

func TestBrowserAddedAgain(t *testing.T) {
	sent := channelFixture(t)
	saveJobs(t, Job{ID: "old", Title: "Red Teamer", Company: "Acme", FirstSeen: time.Now()})
	member := signedIn("public", "192.0.2.1")
	for range 2 { // The second changes nothing and isn't an error.
		if code, reply := emailCall(member, "POST", `{"push":"`+testPush+`"}`); code != 200 || len(reply["channels"].([]interface{})) != 1 {
			t.Fatal(code, reply)
		}
	}
	if code, reply := emailCall(member, "POST", `{"push":"`+testPush+`2","replaces":"`+testPush+`"}`); code != 200 || len(reply["channels"].([]interface{})) != 1 || len(*sent) != 2 {
		t.Fatal(code, reply, len(*sent))
	}
	// Someone else in the same browser doesn't push out the first.
	if code, _ := emailCall(signedIn("invited", "192.0.2.2"), "POST", `{"push":"`+testPush+`2"}`); code != 200 {
		t.Fatal(code)
	}
	if _, reply := emailCall(member, "GET", ""); len(reply["channels"].([]interface{})) != 1 {
		t.Error(reply)
	}
}

// Email confirmed later must not bring what a channel already had, even when
// the first message of all was interrupted.
func TestEmailStartsWhereChannelsAre(t *testing.T) {
	sent := channelFixture(t)
	member := signedIn("public", "192.0.2.1")
	saveJobs(t)
	for _, body := range []string{`{"filter":{}}`, `{"discord":"` + testWebhook + `"}`} {
		if code, reply := emailCall(member, "POST", body); code != 200 {
			t.Fatal(body, code, reply)
		}
	}
	*sent = nil
	day := time.Now().Add(-5 * 24 * time.Hour)
	saveJobs(t, Job{ID: "a", Title: "Red Teamer", Company: "Acme", Source: "lever", FirstSeen: day})
	working := channelSender
	channelSender = func(context.Context, alertChannel, string) error { panic("crash") }
	func() {
		defer func() { recover() }()
		sendEmailAlerts(day.Add(time.Hour))
	}()
	channelSender = working
	sendEmailAlerts(day.Add(2 * time.Hour))
	if len(*sent) != 1 {
		t.Fatalf("the first alert was lost: %d", len(*sent))
	}
	userStoreMu.RLock()
	saved, err := readEmailAlertsUnsafe("public")
	userStoreMu.RUnlock()
	if err != nil || !saved.SeenThrough.Equal(day) {
		t.Errorf("email would start at %v, want %v (%v)", saved.SeenThrough, day, err)
	}
}
