package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/fr4nk3nst1ner/salarysleuth/jobtracker/internal/trace"
)

const (
	ollamaCloud      = "https://ollama.com"
	ollamaModel      = "glm-5.4"        // gpt-oss:120b overlooked what a resume says.
	ollamaWait       = 85 * time.Second // Less than the server's own limit, and Cloudflare's.
	ollamaAtOnce     = 2                // Requests under way, for the whole site.
	ollamaMostTokens = 6000             // Of an answer, thinking included.
	ollamaDaily      = 15               // Requests a day, for the whole site.
)

var (
	errOllamaLimit  = errors.New("this month's limit for Ollama is reached")
	errOllamaDay    = errors.New("today's limit for Ollama is reached")
	errOllamaBusy   = errors.New("Ollama is busy with other requests")
	errOllamaAnswer = errors.New("Ollama gave no usable answer")
)

// ollamaClient asks a model on Ollama, within a monthly number of requests. Nil
// means the site has no key, and everything that needs it is hidden.
type ollamaClient struct {
	address, key, model string
	limit               int // Requests a month.
	http                *http.Client
	mu                  sync.Mutex
	open                int             // Requests under way.
	busy                map[string]bool // Who has one under way.
	now                 func() time.Time
}

var ollama *ollamaClient

// ollamaUse is ollama_use.json: the requests sent this month, and on its last day.
type ollamaUse struct {
	Month    string `json:"month"`
	Requests int    `json:"requests"`
	Day      string `json:"day,omitempty"`
	Today    int    `json:"today,omitempty"`
}

func ollamaUseFile() string { return filepath.Join(config.DataDir, "ollama_use.json") }

func startOllama() {
	key := os.Getenv("OLLAMA_API_KEY")
	if key == "" {
		log.Printf("Ollama: off (no OLLAMA_API_KEY)")
		return
	}
	limit := 300
	if text := os.Getenv("OLLAMA_MONTHLY_REQUESTS"); text != "" {
		var err error
		if limit, err = strconv.Atoi(text); err != nil || limit < 1 || limit > 1000000 {
			log.Printf("Ollama: off, because OLLAMA_MONTHLY_REQUESTS is not a number between 1 and 1000000")
			return
		}
	}
	address := ollamaCloud
	if text := os.Getenv("OLLAMA_ADDRESS"); text != "" {
		// The key goes to this address, so it must be one that keeps it secret.
		at, err := url.Parse(text)
		local := err == nil && (at.Hostname() == "localhost" || at.Hostname() == "127.0.0.1" || at.Hostname() == "::1")
		if err != nil || at.Host == "" || at.User != nil || at.RawQuery != "" || at.Fragment != "" || strings.Trim(at.Path, "/") != "" || at.Scheme != "https" && !(at.Scheme == "http" && local) {
			log.Printf("Ollama: off, because OLLAMA_ADDRESS is not an https address, or an http one on this machine")
			return
		}
		address = at.Scheme + "://" + at.Host
	}
	model := ollamaModel
	if text := os.Getenv("OLLAMA_MODEL"); text != "" {
		model = text
	}
	ollama = newOllama(address, key, model, limit)
	log.Printf("Ollama: on, model %s, at most %d requests a month", model, limit)
}

func newOllama(address, key, model string, limit int) *ollamaClient {
	transport := http.DefaultTransport.(*http.Transport).Clone()
	transport.Proxy = nil // Never through the proxies that searches use.
	return &ollamaClient{address: address, key: key, model: model, limit: limit, busy: make(map[string]bool), now: time.Now,
		http: &http.Client{Transport: transport, CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse // The key isn't sent on to another address.
		}}}
}

// begin lets one account have one request under way, and the site a few. The
// caller must end it.
func (c *ollamaClient) begin(who string) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.busy[who] || len(c.busy) >= ollamaAtOnce {
		return errOllamaBusy
	}
	c.busy[who] = true
	return nil
}

func (c *ollamaClient) end(who string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	delete(c.busy, who)
}

// reserve counts a request before it is sent. It refuses one past the limit,
// and every request while the file can't be read or written.
func (c *ollamaClient) reserve() error {
	c.mu.Lock()
	defer c.mu.Unlock()
	use, err := c.useLocked()
	if err != nil {
		return err
	}
	if use.Requests >= c.limit {
		return errOllamaLimit
	}
	if day := c.now().UTC().Format(time.DateOnly); use.Day < day {
		use.Day, use.Today = day, c.open
	}
	if use.Today >= ollamaDaily {
		return errOllamaDay
	}
	use.Requests++
	use.Today++
	if err := saveOllamaUse(use); err != nil {
		return err
	}
	c.open++
	return nil
}

// settle ends a reservation. A request that was turned away isn't counted.
func (c *ollamaClient) settle(counted bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.open--
	if counted {
		return
	}
	use, err := c.useLocked()
	if err == nil {
		use.Requests, use.Today = max(0, use.Requests-1), max(0, use.Today-1)
		err = saveOllamaUse(use)
	}
	if err != nil {
		log.Printf("Ollama's count not corrected: %v", err)
	}
}

func saveOllamaUse(use ollamaUse) error {
	data, err := json.Marshal(use)
	if err != nil {
		return err
	}
	return writeStore(ollamaUseFile(), data)
}

// useLocked reads this month's count. A new month starts from the requests
// still under way; a clock that went back doesn't start a month.
func (c *ollamaClient) useLocked() (ollamaUse, error) {
	month := c.now().UTC().Format("2006-01")
	data, err := os.ReadFile(ollamaUseFile())
	if errors.Is(err, fs.ErrNotExist) && !brokenLink(ollamaUseFile()) {
		return ollamaUse{Month: month, Requests: c.open}, nil
	}
	if err != nil {
		return ollamaUse{}, err
	}
	use, err := decodeOllamaUse(data)
	if err == nil && use.Month < month {
		use = ollamaUse{Month: month, Requests: c.open, Day: use.Day, Today: use.Today}
	}
	return use, err
}

func decodeOllamaUse(data []byte) (ollamaUse, error) {
	var stored struct {
		Month    string
		Requests *int
		Day      string
		Today    int
	}
	if json.Unmarshal(data, &stored) != nil || stored.Requests == nil || *stored.Requests < 0 || stored.Today < 0 {
		return ollamaUse{}, errStoreDamaged
	}
	if _, err := time.Parse("2006-01", stored.Month); err != nil {
		return ollamaUse{}, errStoreDamaged
	}
	if _, err := time.Parse(time.DateOnly, stored.Day); err != nil && stored.Day != "" {
		return ollamaUse{}, errStoreDamaged
	}
	return ollamaUse{Month: stored.Month, Requests: *stored.Requests, Day: stored.Day, Today: stored.Today}, nil
}

// keepOllamaUse carries the count over a restore, so an old backup doesn't
// allow the same month's requests twice. A damaged file stays, and pauses it.
func keepOllamaUse(root, staging string) error {
	names := []string{filepath.Join(staging, "ollama_use.json"), filepath.Join(root, "ollama_use.json")}
	if _, err := os.Lstat(filepath.Join(root, restoreMarker)); err == nil {
		// An interrupted restore may have moved it already.
		moved, err := filepath.Glob(filepath.Join(root, replacedPrefix+"*", "ollama_use.json"))
		if err != nil {
			return err
		}
		names = append(names, moved...)
	}
	var kept []byte
	var most ollamaUse
	for _, name := range names {
		data, err := os.ReadFile(name)
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}
		if err != nil {
			return err
		}
		use, err := decodeOllamaUse(data)
		if err != nil {
			kept = data
			break
		}
		if kept == nil || use.Month > most.Month || use.Month == most.Month && use.Requests > most.Requests {
			kept, most = data, use
		}
	}
	if kept == nil {
		return nil
	}
	return writeStore(names[0], kept)
}

// ask sends the instructions and the data, and returns the model's text.
// Counted says whether the request counts toward the month.
func (c *ollamaClient) ask(ctx context.Context, feature, instructions, data string) (text string, counted bool, err error) {
	if err := c.reserve(); err != nil {
		return "", false, err
	}
	// Someone closing the page doesn't undo the request, so read its answer.
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), ollamaWait)
	defer cancel()
	ctx, span := trace.Start(ctx, trace.Client, "ollama "+feature)
	problem := ""
	defer func() { span.End(problem) }()

	asked := map[string]any{
		"model": c.model, "stream": false,
		"messages": []map[string]string{{"role": "system", "content": instructions}, {"role": "user", "content": data}},
		"options":  map[string]any{"temperature": 0.3, "num_predict": ollamaMostTokens},
	}
	if strings.HasPrefix(c.model, "gpt-oss") {
		asked["think"] = "medium" // It can't be turned off for this model.
	}
	body, err := json.Marshal(asked)
	if err != nil {
		c.settle(false)
		return "", false, err
	}
	request, err := http.NewRequestWithContext(ctx, http.MethodPost, c.address+"/api/chat", bytes.NewReader(body))
	if err != nil {
		c.settle(false)
		return "", false, err
	}
	request.Header.Set("Content-Type", "application/json")
	request.Header.Set("Authorization", "Bearer "+c.key)
	reply, err := c.http.Do(request)
	if err != nil {
		// It may have been answered, so it stays counted. The error can name the
		// address, never the key.
		problem = "no reply"
		c.settle(true)
		return "", true, errors.New("no reply from Ollama")
	}
	defer reply.Body.Close()
	if reply.StatusCode != http.StatusOK {
		io.Copy(io.Discard, io.LimitReader(reply.Body, 64<<10))
		problem = fmt.Sprintf("status %d", reply.StatusCode)
		// Turned away before any work, or sent somewhere else.
		turnedAway := reply.StatusCode < 500 && reply.StatusCode != http.StatusRequestTimeout
		c.settle(!turnedAway)
		return "", !turnedAway, fmt.Errorf("Ollama answered with status %d", reply.StatusCode)
	}
	var answer struct {
		Message struct {
			Content string `json:"content"`
		} `json:"message"`
		Done     bool   `json:"done"`
		Reason   string `json:"done_reason"`
		Prompt   int    `json:"prompt_eval_count"`
		Produced int    `json:"eval_count"`
	}
	read, err := io.ReadAll(io.LimitReader(reply.Body, 1<<20))
	c.settle(true)
	if err != nil || json.Unmarshal(read, &answer) != nil {
		problem = "not the JSON expected"
		return "", true, errOllamaAnswer
	}
	span.Set("gen_ai.usage.input_tokens", answer.Prompt)
	span.Set("gen_ai.usage.output_tokens", answer.Produced)
	if !answer.Done || answer.Reason == "length" || strings.TrimSpace(answer.Message.Content) == "" {
		problem = "stopped: " + firstLetters(answer.Reason, 20)
		return "", true, fmt.Errorf("%w (%s)", errOllamaAnswer, problem)
	}
	return answer.Message.Content, true, nil
}

// ollamaStatus is what the admin page shows, or nil without a key.
func ollamaStatus() map[string]any {
	if ollama == nil {
		return nil
	}
	ollama.mu.Lock()
	defer ollama.mu.Unlock()
	use, err := ollama.useLocked()
	if err != nil {
		return map[string]any{"problem": "ollama_use.json can't be read, so resume feedback is paused."}
	}
	return map[string]any{"month": use.Month, "requests": use.Requests, "limit": ollama.limit}
}

// ollamaFailed answers a visitor whose request to Ollama didn't work out.
func ollamaFailed(w http.ResponseWriter, feature string, err error) {
	log.Printf("Ollama, %s: %v", feature, err)
	switch {
	case errors.Is(err, errOllamaLimit):
		jsonError(w, "This has been used so much that it is paused until next month.", http.StatusServiceUnavailable)
	case errors.Is(err, errOllamaDay):
		jsonError(w, "All of today's feedback for this site has been given. Try again tomorrow.", http.StatusServiceUnavailable)
	case errors.Is(err, errOllamaAnswer):
		jsonError(w, "That didn't give a usable result. Please try again.", http.StatusBadGateway)
	default:
		jsonError(w, "This isn't available right now. Try again later.", http.StatusServiceUnavailable)
	}
}
