package main

import (
	"encoding/json"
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
)

const goodFeedback = "**Strong points**\n- Red teaming at <b>Acme</b>\n- Python\nGaps for these jobs:\n* No cloud work, see https://evil.example.com/x\n  which Globex asks for\nChanges to make\n1. \"Led penetration tests\": move this up\nBest fits\n- Acme, Pentester: close match"

// fakeOllama answers like the cloud API.
func fakeOllama(t *testing.T, limit int, reply func(w http.ResponseWriter, body string)) *atomic.Int64 {
	t.Helper()
	calls := &atomic.Int64{}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		body, _ := io.ReadAll(r.Body)
		if r.URL.Path != "/api/chat" || r.Header.Get("Authorization") != "Bearer test" {
			t.Errorf("%s without the key", r.URL.Path)
		}
		reply(w, string(body))
	}))
	ollama = newOllama(server.URL, "test", ollamaModel, limit)
	t.Cleanup(func() { server.Close(); ollama = nil })
	return calls
}

func ollamaSays(w http.ResponseWriter, reason, text string) {
	json.NewEncoder(w).Encode(map[string]any{"message": map[string]string{"role": "assistant", "content": text}, "done": true, "done_reason": reason, "prompt_eval_count": 900, "eval_count": 300})
}

func feedbackBody(resume string, jobs int) string {
	job := map[string]any{"company": "Acme", "title": "Pentester", "years": 5, "skills": []string{"Python"}, "needs": []string{"Burp Suite"}}
	list := make([]any, jobs)
	for i := range list {
		list[i] = job
	}
	body, _ := json.Marshal(map[string]any{"resume": resume, "jobs": list})
	return string(body)
}

var testResume = "Ann Lee, ann@example.com, 469-555-0199, linkedin.com/in/ann\n" + strings.Repeat("Led penetration tests at Acme. ", 20)

func askFeedback(who *visitor, body string) (int, string) {
	code, reply := who.call(requireAuth(handleResumeFeedback), "POST", "/api/resume/feedback", body)
	return code, fmt.Sprint(reply)
}

func usedOllama(t *testing.T) int {
	t.Helper()
	ollama.mu.Lock()
	defer ollama.mu.Unlock()
	use, err := ollama.useLocked()
	if err != nil {
		t.Fatal(err)
	}
	return use.Requests
}

func TestResumeFeedback(t *testing.T) {
	publicFixture(t)
	anna := signedIn("public", "192.0.2.1")
	body := feedbackBody(testResume, 2)
	if code, _ := askFeedback(anna, body); code != 404 {
		t.Fatalf("without a key: %d", code)
	}
	var sent atomic.Value
	answer := atomic.Value{}
	answer.Store(goodFeedback)
	calls := fakeOllama(t, 50, func(w http.ResponseWriter, body string) {
		sent.Store(body)
		ollamaSays(w, "stop", answer.Load().(string))
	})
	if code, _ := askFeedback(&visitor{address: "192.0.2.9"}, body); code != 401 {
		t.Errorf("signed out: %d", code)
	}
	for name, bad := range map[string]string{"no JSON": "x", "short": feedbackBody("me", 1), "no jobs": feedbackBody(testResume, 0), "many jobs": feedbackBody(testResume, 9), "huge": feedbackBody(strings.Repeat("x", 100<<10), 1)} {
		if code, _ := askFeedback(anna, bad); code != 400 {
			t.Errorf("%s: %d", name, code)
		}
	}
	if calls.Load() != 0 {
		t.Fatal("a refused request reached Ollama")
	}
	code, reply := askFeedback(anna, body)
	if code != 200 || !strings.Contains(reply, "No cloud work, see which Globex asks for") || strings.Contains(reply, "evil") || strings.Contains(reply, "**") || !strings.Contains(reply, "Best fits") {
		t.Errorf("feedback: %d %s", code, reply)
	}
	for _, private := range []string{"ann@example.com", "555-0199", "linkedin.com", "public"} {
		if strings.Contains(sent.Load().(string), private) {
			t.Errorf("sent %q", private)
		}
	}
	if !strings.Contains(sent.Load().(string), "Led penetration tests") || !strings.Contains(sent.Load().(string), "Burp Suite") {
		t.Error("the resume or the job wasn't sent")
	}
	answer.Store("NOT A RESUME")
	if code, _ := askFeedback(anna, body); code != 422 {
		t.Errorf("no resume: %d", code)
	}
	answer.Store("Sure! Here is a poem.")
	if code, _ := askFeedback(anna, body); code != 502 {
		t.Errorf("another answer: %d", code)
	}
	// Three a day for an account, whatever came of them.
	if code, reply := askFeedback(anna, body); code != 429 || calls.Load() != 3 || usedOllama(t) != 3 {
		t.Errorf("fourth of the day: %d %s, %d calls", code, reply, calls.Load())
	}
	files, _ := filepath.Glob(filepath.Join(config.DataDir, "*"))
	for _, name := range files {
		if data, _ := os.ReadFile(name); strings.Contains(string(data), "penetration tests") {
			t.Errorf("%s keeps the resume", name)
		}
	}
}

func TestResumeFeedbackLimits(t *testing.T) {
	publicFixture(t)
	status, wait := atomic.Int64{}, make(chan bool)
	calls := fakeOllama(t, 5, func(w http.ResponseWriter, body string) {
		switch code := int(status.Load()); code {
		case 0:
			ollamaSays(w, "stop", goodFeedback)
		case 1:
			<-wait
			ollamaSays(w, "stop", goodFeedback)
		case 302:
			w.Header().Set("Location", "/elsewhere")
			w.WriteHeader(302)
		default:
			w.WriteHeader(code)
			fmt.Fprint(w, `{"error":"secret detail"}`)
		}
	})
	body := feedbackBody(testResume, 1)
	anna := signedIn("public", "192.0.2.1")
	// Turned away: nothing used up, and no detail shown.
	for _, code := range []int64{401, 402, 429, 302} {
		status.Store(code)
		if got, reply := askFeedback(anna, body); got != 503 || strings.Contains(reply, "secret") || usedOllama(t) != 0 {
			t.Errorf("status %d: %d %s, %d used", code, got, reply, usedOllama(t))
		}
	}
	// A server error may have cost something.
	status.Store(500)
	if askFeedback(anna, body); usedOllama(t) != 1 {
		t.Errorf("after an error: %d used", usedOllama(t))
	}
	// One at a time for a person.
	status.Store(1)
	before := calls.Load()
	var group sync.WaitGroup
	group.Add(1)
	go func() { defer group.Done(); askFeedback(anna, body) }()
	for i := 0; calls.Load() == before && i < 500; i++ {
		time.Sleep(10 * time.Millisecond)
	}
	if code, _ := askFeedback(anna, body); code != 429 {
		t.Errorf("a second at once: %d", code)
	}
	close(wait)
	group.Wait()
	// The address's limit holds for new accounts, and the month's for everyone.
	status.Store(0)
	ben := signedIn("invited", "192.0.2.2")
	for i := 0; i < 3; i++ {
		if code, reply := askFeedback(ben, body); code != 200 {
			t.Fatalf("within the month: %d %s", code, reply)
		}
	}
	publicUsage = newUsageLimiter()
	if code, reply := askFeedback(ben, body); code != 503 || !strings.Contains(reply, "until next month") || usedOllama(t) != 5 {
		t.Errorf("past the month: %d %s, %d used", code, reply, usedOllama(t))
	}
	ollama.now = func() time.Time { return time.Now().AddDate(0, 1, 1) }
	if code, _ := askFeedback(ben, body); code != 200 || usedOllama(t) != 1 {
		t.Errorf("the next month: %d, %d used", code, usedOllama(t))
	}
	for _, damaged := range []string{"", "{}", `{"month":"2026-13","requests":1}`, `{"month":"2026-12","requests":-1}`, `{"month":"2026-12","requests":1,"day":"x"}`, `{"month":"2026-12","requests":1,"today":-5}`} {
		os.WriteFile(ollamaUseFile(), []byte(damaged), 0o600)
		publicUsage = newUsageLimiter()
		before := calls.Load()
		if code, _ := askFeedback(ben, body); code != 503 || calls.Load() != before {
			t.Errorf("with a damaged count %q: %d", damaged, code)
		}
		if checkData(map[string][]byte{"ollama_use.json": []byte(damaged)}) == nil {
			t.Errorf("a backup with %q passes", damaged)
		}
	}
}

func TestFeedbackPerAddress(t *testing.T) {
	publicFixture(t)
	fakeOllama(t, 50, func(w http.ResponseWriter, body string) { ollamaSays(w, "stop", goodFeedback) })
	got := 0
	for _, name := range []string{"public", "invited", "public", "invited", "public", "invited", "admin", "admin"} {
		if code, _ := askFeedback(signedIn(name, "192.0.2.7"), feedbackBody(testResume, 1)); code == 200 {
			got++
		}
	}
	if got != 6 {
		t.Errorf("one address got %d, want 6", got)
	}
}

// A restart forgets what each account used, but not what the site did.
func TestOllamaDailyLimit(t *testing.T) {
	publicFixture(t)
	calls := fakeOllama(t, 50, func(w http.ResponseWriter, body string) { ollamaSays(w, "stop", goodFeedback) })
	ask := func() (int, string) {
		publicUsage = newUsageLimiter()
		again := newOllama(ollama.address, "test", ollamaModel, 50)
		again.now = ollama.now
		ollama = again
		return askFeedback(signedIn("public", "192.0.2.1"), feedbackBody(testResume, 1))
	}
	now := time.Date(2026, 12, 31, 12, 0, 0, 0, time.UTC)
	ollama.now = func() time.Time { return now }
	for i := 0; i < ollamaDaily; i++ {
		if code, reply := ask(); code != 200 {
			t.Fatalf("request %d: %d %s", i+1, code, reply)
		}
	}
	if code, reply := ask(); code != 503 || !strings.Contains(reply, "tomorrow") || calls.Load() != ollamaDaily {
		t.Errorf("past the day: %d %s", code, reply)
	}
	now = now.AddDate(0, 0, 1)
	if code, _ := ask(); code != 200 || usedOllama(t) != 1 {
		t.Errorf("the next day, in a new month: %d, %d used", code, usedOllama(t))
	}
}

func TestContactsAreTakenOut(t *testing.T) {
	data, err := os.ReadFile("testdata/contacts.json")
	if err != nil {
		t.Fatal(err)
	}
	var cases [][2]string
	if err := json.Unmarshal(data, &cases); err != nil {
		t.Fatal(err)
	}
	for _, test := range cases {
		if got := feedbackText(test[0], 12000); got != test[1] {
			t.Errorf("%q: %q, want %q", test[0], got, test[1])
		}
	}
	if got := feedbackLine("Booking.com", 100); got != "Booking.com" {
		t.Errorf("company: %q", got)
	}
	got := fmt.Sprint(feedbackSections("## Gaps for these jobs\n- No C# or F# shown\n- **Booking.com** asks for snake_case"))
	if got != "[{Gaps for these jobs [No C# or F# shown Booking.com asks for snake_case]}]" {
		t.Errorf("sections: %s", got)
	}
}

func TestRestoreKeepsOllamaCount(t *testing.T) {
	root, staging := t.TempDir(), t.TempDir()
	os.WriteFile(filepath.Join(root, "ollama_use.json"), []byte(`{"month":"2026-12","requests":40}`), 0o600)
	os.WriteFile(filepath.Join(staging, "ollama_use.json"), []byte(`{"month":"2026-12","requests":3}`), 0o600)
	if err := keepOllamaUse(root, staging); err != nil {
		t.Fatal(err)
	}
	if data, _ := os.ReadFile(filepath.Join(staging, "ollama_use.json")); !strings.Contains(string(data), "40") {
		t.Errorf("a restore set the count back: %s", data)
	}
}

func TestOllamaSettings(t *testing.T) {
	t.Cleanup(func() { ollama = nil })
	for _, test := range []struct {
		key, limit, address string
		on                  bool
	}{{"", "", "", false}, {"k", "", "", true}, {"k", "20", "http://127.0.0.1:1", true}, {"k", "0", "", false}, {"k", "x", "", false}, {"k", "", "http://ollama.com", false}, {"k", "", "https://me:pw@ollama.com", false}, {"k", "", "https://ollama.com/x", false}} {
		ollama = nil
		t.Setenv("OLLAMA_API_KEY", test.key)
		t.Setenv("OLLAMA_MONTHLY_REQUESTS", test.limit)
		t.Setenv("OLLAMA_ADDRESS", test.address)
		if startOllama(); (ollama != nil) != test.on {
			t.Errorf("%+v: on %v", test, ollama != nil)
		}
	}
}

// The made-up ones are what a model really suggested.
func TestFeedbackSuggestsNothingMadeUp(t *testing.T) {
	resume := "Directed M&A cybersecurity due diligence, briefing executive leader\nship on risk exposure\nBuilt AI-dri\nven tooling in Python\nBBA, Computer Information Systems"
	for point, kept := range map[string]bool{
		`"Directed M&A cybersecurity due diligence": say how many companies, and move it up.`:      true,
		`“briefing executive leadership on risk exposure” - add what they decided.`:                true,
		`"Built AI-driven tooling in Python": add a number, such as hours saved.`:                  true,
		`"Directed M&A … risk exposure": shorten it.`:                                              true,
		`"Directed M&A cybersecurity due diligence": if you tested SOX controls there, say so.`:    true,
		`"Directed M&A cybersecurity due diligence": add SOX 404 control testing.`:                 false,
		`"Built AI-driven tooling in Python": mention Jenkins/GitHub Actions.`:                     false,
		`"Directed M&A cybersecurity due diligence": change to "Led SOX control testing".`:         false,
		`Insert "Participated in SOX 404 control testing during M&A due diligence at Salesforce."`: false,
		`Include “Bachelor of Science in Computer Science” or equivalent if applicable.`:           false,
		`Add a line on cloud audits.`: false,
	} {
		got := honestFeedback([]feedbackSection{{"Strong points", []string{"SOX work"}}, {"Changes to make", []string{point}}}, resume)
		if (len(got) == 2) != kept || got[0].Heading != "Strong points" {
			t.Errorf("%s: kept %v", point, len(got) == 2)
		}
	}
}
