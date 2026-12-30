package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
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
	// A new month starts at nothing; the clock going back doesn't.
	now := time.Now()
	claude.now = func() time.Time { return now.AddDate(0, 0, 40) }
	if spent(t).Spent != 0 {
		t.Errorf("new month %+v", spent(t))
	}
	// A damaged file pauses Claude and stays as it is.
	answers(0, "end_turn", "{}")
	if err := os.WriteFile(claudeSpendFile(), []byte("{"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := claude.ask(t.Context(), question, &answer); !errors.Is(err, errStoreDamaged) || claudeStatus()["problem"] == nil {
		t.Errorf("damaged: %v %v", err, claudeStatus())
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
	message.Store("Hi, thank you. Could the base be $190k?")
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
	message.Store("Hi, I have another offer of $250,000.") // Made up, so never shown.
	if code, body := ask(anna, `{"job_id":"one","ask":190000}`); code != 502 || strings.Contains(body, "250") {
		t.Errorf("made up: %d %s", code, body)
	}
	message.Store("Hi, thank you.")
	code := 0
	for range 4 {
		code, _ = ask(anna, `{"job_id":"one"}`)
	}
	if code != 429 {
		t.Errorf("sixth draft of the day: %d", code)
	}
}

func TestNewNumber(t *testing.T) {
	data := `{"offered_base":"$190,000","ask":"$210,000","postings":[{"pay":"$180,000 - $220,500"}]}`
	for text, want := range map[string]string{
		"$210k and $180,000 to $220.5K": "", "no figures": "", "$210,000.": "", "0.21m": "",
		"$215,000": "$215,000", "a 10% raise": "10", "$20,000 more": "$20,000",
	} {
		if got := newNumber(text, data); strings.Trim(got, " ") != strings.TrimPrefix(want, "$") {
			t.Errorf("%q: %q, want %q", text, got, want)
		}
	}
}
