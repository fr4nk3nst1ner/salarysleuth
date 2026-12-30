package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/anthropics/anthropic-sdk-go/v2/option"
)

// fakeClaude answers like the API, and keeps the last request.
func fakeClaude(t *testing.T, limit float64, reply func(w http.ResponseWriter, body string)) *atomic.Int64 {
	t.Helper()
	calls := &atomic.Int64{}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		body, _ := io.ReadAll(r.Body)
		if r.URL.Path != "/v1/messages" || r.Header.Get("Authorization") != "Bearer test" {
			t.Errorf("%s without the key", r.URL.Path)
		}
		reply(w, string(body))
	}))
	claude = newClaude(limit, option.WithAPIKey("test"), option.WithBaseURL(server.URL))
	t.Cleanup(func() { server.Close(); claude = nil })
	return calls
}

func claudeSays(w http.ResponseWriter, stop, text string) {
	w.Header().Set("Content-Type", "application/json")
	fmt.Fprintf(w, `{"id":"m","type":"message","role":"assistant","model":"claude-opus-5-6","content":[{"type":"thinking","thinking":"","signature":"x"},{"type":"text","text":%q}],"stop_reason":%q,"usage":{"input_tokens":1000,"output_tokens":500}}`, text, stop)
}

func spent(t *testing.T) claudeSpend {
	t.Helper()
	claude.mu.Lock()
	defer claude.mu.Unlock()
	spend, err := claude.spendLocked()
	if err != nil {
		t.Fatal(err)
	}
	return spend
}

func TestClaudeCostsAreCounted(t *testing.T) {
	config.DataDir = t.TempDir()
	question := claudeQuestion{Feature: "test", Instructions: "Be brief.", Data: "{}", Schema: offerMessageSchema, MaxTokens: 1000}
	var answer struct{ Message string }
	type reply struct {
		status     int
		stop, text string
	}
	var next atomic.Pointer[reply]
	answers := func(status int, stop, text string) { next.Store(&reply{status, stop, text}) }
	answers(0, "end_turn", `{"message":"ok"}`)
	fakeClaude(t, 1, func(w http.ResponseWriter, body string) {
		status, stop, text := next.Load().status, next.Load().stop, next.Load().text
		if status == -1 {
			panic(http.ErrAbortHandler)
		}
		if status > 0 {
			w.WriteHeader(status)
			fmt.Fprint(w, `{"type":"error","error":{"type":"api_error","message":"no"}}`)
			return
		}
		if !strings.Contains(body, `"model":"claude-opus-5-6"`) || !strings.Contains(body, `"json_schema"`) || strings.Contains(body, `"tools"`) {
			t.Errorf("request %s", body)
		}
		claudeSays(w, stop, text)
	})
	cost := int64(1000*claudeInputPrice + 500*claudeOutputPrice)
	if billed, err := claude.ask(t.Context(), question, &answer); err != nil || !billed || answer.Message != "ok" || spent(t).Spent != cost || spent(t).Calls != 1 {
		t.Fatalf("%v %v %+v %+v", billed, err, answer, spent(t))
	}
	// Refused, cut off and unreadable answers are billed but never used.
	for _, stop := range []string{"refusal", "max_tokens", "schema_enforcement_failed"} {
		answers(0, stop, `{"message":"ok"}`)
		if billed, err := claude.ask(t.Context(), question, &answer); !billed || !errors.Is(err, errClaudeAnswer) {
			t.Errorf("%s: %v %v", stop, billed, err)
		}
	}
	answers(0, "end_turn", "Sorry, no")
	if _, err := claude.ask(t.Context(), question, &answer); !errors.Is(err, errClaudeAnswer) {
		t.Errorf("not JSON: %v", err)
	}
	if spent(t).Spent != 5*cost {
		t.Errorf("spent %+v", spent(t))
	}
	// An error reply costs nothing. No reply may have cost the most it can.
	for _, status := range []int{401, 429, 529} {
		answers(status, "", "")
		if billed, err := claude.ask(t.Context(), question, &answer); billed || err == nil || strings.Contains(err.Error(), "test") {
			t.Errorf("status %d: %v %v", status, billed, err)
		}
	}
	if spent(t).Spent != 5*cost || spent(t).Calls != 5 {
		t.Errorf("after errors %+v", spent(t))
	}
	answers(-1, "", "")
	if billed, err := claude.ask(t.Context(), question, &answer); !billed || err == nil || spent(t).Spent < 5*cost+1000*claudeOutputPrice {
		t.Errorf("cut off: %v %v %+v", billed, err, spent(t))
	}
	// A server error or a lost connection may have been billed.
	before := spent(t).Spent
	answers(504, "", "")
	if billed, err := claude.ask(t.Context(), question, &answer); !billed || err == nil || spent(t).Spent <= before {
		t.Errorf("504: %v %v %+v", billed, err, spent(t))
	}
	// Someone leaving the page still gets the real cost counted.
	answers(0, "end_turn", `{"message":"ok"}`)
	left, leave := context.WithCancel(t.Context())
	leave()
	before = spent(t).Spent
	if _, err := claude.ask(left, question, &answer); err != nil || spent(t).Spent != before+cost {
		t.Errorf("left: %v %+v", err, spent(t))
	}
	// A new month starts at nothing.
	now := time.Now()
	claude.now = func() time.Time { return now.AddDate(0, 0, 40) }
	if spent(t).Spent != 0 {
		t.Errorf("new month %+v", spent(t))
	}
	// A damaged file pauses Claude and stays as it is.
	for _, damaged := range []string{"{", "{}", `{"month":null,"spent":49,"calls":1}`, `{"month":"0","spent":49,"calls":1}`, `{"month":"2026-12","calls":1}`, `{"month":"2026-12","spent":-1,"calls":1}`} {
		if err := os.WriteFile(claudeSpendFile(), []byte(damaged), 0600); err != nil {
			t.Fatal(err)
		}
		if _, err := claude.ask(t.Context(), question, &answer); !errors.Is(err, errStoreDamaged) || claudeStatus()["problem"] == nil {
			t.Errorf("%s: %v %v", damaged, err, claudeStatus())
		}
		if err := checkData(map[string][]byte{"claude_spend.json": []byte(damaged)}); err == nil {
			t.Errorf("%s passes as a backup", damaged)
		}
	}
}

func TestClaudeCostsOverMonths(t *testing.T) {
	config.DataDir = t.TempDir()
	claude = newClaude(1)
	t.Cleanup(func() { claude = nil })
	december := time.Date(2026, 12, 31, 23, 59, 0, 0, time.UTC)
	claude.now = func() time.Time { return december }
	if err := errors.Join(claude.reserve(600_000), claude.reserve(100_000)); err != nil {
		t.Fatal(err)
	}
	claude.settle(100_000, 50_000)
	claude.now = func() time.Time { return december.Add(time.Hour) }
	// The call under way counts in January too.
	if err := claude.reserve(500_000); !errors.Is(err, errClaudeLimit) || spent(t).Spent != 600_000 {
		t.Errorf("%v %+v", err, spent(t))
	}
	claude.settle(600_000, 200_000)
	if got := spent(t); got.Month != "2027-01" || got.Spent != 200_000 {
		t.Errorf("%+v", got)
	}
	// With the clock back in December, January's limit still holds.
	claude.now = func() time.Time { return december }
	if err := errors.Join(claude.reserve(800_000)); err != nil {
		t.Error(err)
	}
	if err := claude.reserve(1); !errors.Is(err, errClaudeLimit) {
		t.Error(err)
	}
}

func TestRestoreKeepsClaudeCosts(t *testing.T) {
	const small, large, later = `{"month":"2026-12","spent":1,"calls":1}`, `{"month":"2026-12","spent":49,"calls":9}`, `{"month":"2027-01","spent":2,"calls":1}`
	for _, test := range []struct{ backup, live, moved, want string }{
		{small, large, "", large}, {large, later, "", later}, {"", large, "", large}, {small, "", "", small}, {small, "{", "", "{"}, {small, "", large, large}, {"", "", "", ""},
	} {
		root, staging := t.TempDir(), t.TempDir()
		for folder, text := range map[string]string{staging: test.backup, root: test.live, filepath.Join(root, replacedPrefix+"1"): test.moved} {
			if text != "" {
				if err := writeStore(filepath.Join(folder, "claude_spend.json"), []byte(text)); err != nil {
					t.Fatal(err)
				}
			}
		}
		if test.moved != "" {
			writeStore(filepath.Join(root, restoreMarker), []byte("x"))
		}
		if err := keepClaudeSpend(root, staging); err != nil {
			t.Fatal(err)
		}
		if got, _ := os.ReadFile(filepath.Join(staging, "claude_spend.json")); string(got) != test.want {
			t.Errorf("%+v gave %s", test, got)
		}
	}
}

func TestClaudeLimitHoldsForCallsAtOnce(t *testing.T) {
	config.DataDir = t.TempDir()
	question := claudeQuestion{Feature: "test", Data: "{}", Schema: map[string]any{"type": "object"}, MaxTokens: 1000}
	release := make(chan struct{})
	// Each can cost about 3.2 cents, so 7 cents is enough for two.
	calls := fakeClaude(t, 0.07, func(w http.ResponseWriter, _ string) { <-release; claudeSays(w, "end_turn", "{}") })
	var group sync.WaitGroup
	var refused atomic.Int64
	for range 10 {
		group.Go(func() {
			if _, err := claude.ask(t.Context(), question, &struct{}{}); errors.Is(err, errClaudeLimit) {
				if refused.Add(1) == 8 {
					close(release)
				}
			} else if err != nil {
				t.Error(err)
			}
		})
	}
	group.Wait()
	if calls.Load() != 2 || refused.Load() != 8 {
		t.Errorf("%d calls, %d refused", calls.Load(), refused.Load())
	}
}

func TestOfferMessage(t *testing.T) {
	publicSiteFixture(t)
	anna, ben := signedIn("public", "192.0.2.1"), signedIn("invited", "192.0.2.2")
	ask := func(who *visitor, body string) (int, string) {
		code, reply := who.call(requireAuth(handleOfferMessage), "POST", "/api/saved/message", body)
		return code, fmt.Sprint(reply)
	}
	if code, body := ask(anna, `{}`); code != 404 {
		t.Fatalf("without a key: %d %s", code, body)
	}
	var message, lastSent atomic.Value
	message.Store(goodMessage)
	fakeClaude(t, 50, func(w http.ResponseWriter, body string) {
		lastSent.Store(body)
		text, _ := json.Marshal(map[string]string{"message": message.Load().(string)})
		claudeSays(w, "end_turn", string(text))
	})
	for method, body := range map[string]string{
		"POST": `{"job_id":"one","company":"Somewhere","title":"Software Engineer","location":"Austin, TX"}`,
	} {
		if code, reply := anna.call(requireAuth(handleSavedJobs), method, "/api/saved", body); code != 200 {
			t.Fatal(code, reply)
		}
	}
	if code, reply := anna.call(requireAuth(handleSavedJobs), "PATCH", "/api/saved", `{"job_id":"one","note":"my secret note","offer":{"base":170000,"sign_on":12345}}`); code != 200 {
		t.Fatal(code, reply)
	}
	if code, body := ask(anna, `{"job_id":"one","ask":190000}`); code != 200 || !strings.Contains(body, "$190k") {
		t.Fatalf("%d %s", code, body)
	}
	sent := lastSent.Load().(string)
	if !strings.Contains(sent, "$170,000") || !strings.Contains(sent, "Maker") {
		t.Errorf("the offer or the postings are missing: %s", sent)
	}
	for _, private := range []string{"secret note", "12345", "12,345", "Linked", `"public"`} {
		if strings.Contains(sent, private) {
			t.Errorf("sent %q to Claude", private)
		}
	}
	for body, want := range map[string]int{`{"job_id":"one","ask":100}`: 400, `{"job_id":"one","ask":900000}`: 400, `{"job_id":"none"}`: 404, `x`: 400} {
		if code, reply := ask(anna, body); code != want {
			t.Errorf("%s: %d %s", body, code, reply)
		}
	}
	if code, _ := ask(ben, `{"job_id":"one"}`); code != 404 {
		t.Errorf("another account: %d", code)
	}
	message.Store(strings.Replace(goodMessage, "glad", "glad, with an offer of $250,000 elsewhere,", 1)) // Made up, so never shown.
	if code, body := ask(anna, `{"job_id":"one","ask":190000}`); code != 502 || strings.Contains(body, "250") {
		t.Errorf("made up: %d %s", code, body)
	}
	message.Store(strings.Replace(goodMessage, "be $190k", "go up", 1))
	code := 0
	for range 4 {
		code, _ = ask(anna, `{"job_id":"one"}`)
	}
	if code != 429 {
		t.Errorf("sixth draft of the day: %d", code)
	}
}

const goodMessage = `Hi,

Thank you for the offer. I am glad about the role and the team I would be joining. Could the base be $190k? I would be happy to talk it through this week.

Thank you,`

func TestMessageHasOnlyGivenFacts(t *testing.T) {
	given := messageFacts{Company: "AT&T", Title: "Software Engineer 3", Base: "$170,000", Ask: "$190,000", Postings: []messagePosting{{"Maker 7", "Engineer", "$180,000 - $220,500"}}}
	with := func(text string) string {
		return strings.Replace(goodMessage, "I would be happy", text+" I would be happy", 1)
	}
	for _, good := range []string{goodMessage, with("Maker 7 posts $180,000 to $220.5K."), with("The Software Engineer 3 role is $170,000."), with("One or two others post more.")} {
		if problem := given.problem(good); problem != "" {
			t.Errorf("%s\n%s", problem, good)
		}
	}
	for _, bad := range []string{
		"", "Hi, thank you.", "Here is a poem.", with("I have $215,000 elsewhere."), with("That is a 3% raise."), with("That is a 26% raise."), with("Add $3 or $7."), with("Add 3k."),
		with("I have an offer of two hundred fifty thousand dollars."), with("It is a twenty percent raise."), with("I have 26 years."), with("See https://example.com."), with("```python```"),
		strings.Replace(goodMessage, "$190k", "more", 1), with(strings.Repeat("word ", 250)),
	} {
		if given.problem(bad) == "" {
			t.Errorf("passed: %s", bad)
		}
	}
}
