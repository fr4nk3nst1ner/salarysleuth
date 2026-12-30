package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"log"
	"math"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"sync"
	"time"

	"github.com/anthropics/anthropic-sdk-go/v2"
	"github.com/anthropics/anthropic-sdk-go/v2/option"

	"github.com/fr4nk3nst1ner/salarysleuth/jobtracker/internal/trace"
)

const (
	claudeModel = "claude-opus-5-6"
	// Prices in millionths of a dollar for each token, for claudeModel.
	claudeInputPrice, claudeCachePrice, claudeOutputPrice = 4, 8, 20
	// What the API adds around our text, such as the instructions for a schema.
	claudeExtraTokens = 3000
	claudeWait        = 90 * time.Second // Less than the server's own limit.
)

var (
	errClaudeLimit  = errors.New("this month's limit for Claude is reached")
	errClaudeAnswer = errors.New("Claude gave no usable answer")
)

// claudeClient asks Claude, within a monthly limit. Nil means the site has no
// key, and everything that needs Claude is hidden.
type claudeClient struct {
	api   anthropic.Client
	limit int64 // Millionths of a dollar a month.
	mu    sync.Mutex
	open  int64 // Reserved for calls under way.
	now   func() time.Time
}

var claude *claudeClient

// claudeSpend is claude_spend.json: the current month's costs, in millionths of
// a dollar. Calls under way count at the most they can cost.
type claudeSpend struct {
	Month string `json:"month"`
	Spent int64  `json:"spent"`
	Calls int    `json:"calls"`
}

func claudeSpendFile() string { return filepath.Join(config.DataDir, "claude_spend.json") }

func startClaude() {
	key := os.Getenv("ANTHROPIC_API_KEY")
	if key == "" {
		log.Printf("Claude: off (no ANTHROPIC_API_KEY)")
		return
	}
	limit := 50.0
	if text := os.Getenv("CLAUDE_MONTHLY_LIMIT_USD"); text != "" {
		var err error
		if limit, err = strconv.ParseFloat(text, 64); err != nil || !(limit > 0 && limit <= 10000) {
			log.Printf("Claude: off, because CLAUDE_MONTHLY_LIMIT_USD is not an amount between 0 and 10000")
			return
		}
	}
	claude = newClaude(limit, option.WithAPIKey(key))
	log.Printf("Claude: on, at most $%.2f a month", limit)
}

func newClaude(limit float64, options ...option.RequestOption) *claudeClient {
	// No retries by the SDK: each try can cost money and must be counted.
	options = append([]option.RequestOption{option.WithoutEnvironmentDefaults(), option.WithMaxRetries(0)}, options...)
	return &claudeClient{api: anthropic.NewClient(options...), limit: int64(math.Round(limit * 1e6)), now: time.Now}
}

// reserve counts a call at the most it can cost. It refuses one that would pass
// the limit, and every call while the file can't be read or written.
func (c *claudeClient) reserve(most int64) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	spend, err := c.spendLocked()
	if err != nil {
		return err
	}
	if spend.Spent+most > c.limit {
		return errClaudeLimit
	}
	spend.Spent, spend.Calls = spend.Spent+most, spend.Calls+1
	if err := saveClaudeSpend(spend); err != nil {
		return err
	}
	c.open += most
	return nil
}

// settle replaces a reservation with the real cost. If that fails, the higher
// amount stays counted.
func (c *claudeClient) settle(most, cost int64) {
	c.mu.Lock()
	defer c.mu.Unlock()
	spend, err := c.spendLocked() // A new month starts with this reservation in it.
	if err == nil {
		spend.Spent = max(0, spend.Spent+cost-most)
		if cost == 0 {
			spend.Calls = max(0, spend.Calls-1)
		}
		err = saveClaudeSpend(spend)
	}
	c.open -= most
	if err != nil {
		log.Printf("Claude's cost not corrected: %v", err)
	}
}

func saveClaudeSpend(spend claudeSpend) error {
	data, err := json.Marshal(spend)
	if err != nil {
		return err
	}
	return writeStore(claudeSpendFile(), data)
}

// spendLocked reads the current costs. In a new month they start again from the
// calls still under way; a clock that went back doesn't start a month.
func (c *claudeClient) spendLocked() (claudeSpend, error) {
	month := c.now().UTC().Format("2006-01")
	data, err := os.ReadFile(claudeSpendFile())
	if errors.Is(err, fs.ErrNotExist) && !brokenLink(claudeSpendFile()) {
		return claudeSpend{Month: month, Spent: c.open}, nil
	}
	if err != nil {
		return claudeSpend{}, err
	}
	spend, err := decodeClaudeSpend(data)
	if err == nil && spend.Month < month {
		spend = claudeSpend{Month: month, Spent: c.open}
	}
	return spend, err
}

func decodeClaudeSpend(data []byte) (claudeSpend, error) {
	var stored struct {
		Month        string
		Spent, Calls *int64
	}
	if json.Unmarshal(data, &stored) != nil || stored.Spent == nil || stored.Calls == nil || *stored.Spent < 0 || *stored.Calls < 0 {
		return claudeSpend{}, errStoreDamaged
	}
	if _, err := time.Parse("2006-01", stored.Month); err != nil {
		return claudeSpend{}, errStoreDamaged
	}
	return claudeSpend{Month: stored.Month, Spent: *stored.Spent, Calls: int(*stored.Calls)}, nil
}

// keepClaudeSpend carries the costs over a restore, so an old backup doesn't
// allow the same month's money twice. A damaged file stays, and pauses Claude.
func keepClaudeSpend(root, staging string) error {
	names := []string{filepath.Join(staging, "claude_spend.json"), filepath.Join(root, "claude_spend.json")}
	if _, err := os.Lstat(filepath.Join(root, restoreMarker)); err == nil {
		// An interrupted restore may have moved it already.
		moved, err := filepath.Glob(filepath.Join(root, replacedPrefix+"*", "claude_spend.json"))
		if err != nil {
			return err
		}
		names = append(names, moved...)
	}
	var kept []byte
	var most claudeSpend
	for _, name := range names {
		data, err := os.ReadFile(name)
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}
		if err != nil {
			return err
		}
		spend, err := decodeClaudeSpend(data)
		if err != nil {
			kept = data
			break
		}
		if kept == nil || spend.Month > most.Month || spend.Month == most.Month && spend.Spent > most.Spent {
			kept, most = data, spend
		}
	}
	if kept == nil {
		return nil
	}
	return writeStore(names[0], kept)
}

// claudeQuestion is one request. Data is text from visitors or postings; the
// model has no tools, so the most it can do is answer badly.
type claudeQuestion struct {
	Feature, Instructions, Data string
	Schema                      map[string]any
	MaxTokens                   int64 // Thinking included.
}

// ask fills answer from Claude's reply. Billed says whether it cost anything.
func (c *claudeClient) ask(ctx context.Context, question claudeQuestion, answer any) (billed bool, err error) {
	schema, err := json.Marshal(question.Schema)
	if err != nil {
		return false, err
	}
	// A token is at least one byte, so this is more than the text can cost.
	most := int64(len(question.Instructions)+len(question.Data)+2*len(schema)+claudeExtraTokens)*claudeInputPrice + question.MaxTokens*claudeOutputPrice
	if err := c.reserve(most); err != nil {
		return false, err
	}
	// Someone closing the page doesn't undo the cost, so read what it was.
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), claudeWait)
	defer cancel()
	_, span := trace.Start(ctx, trace.Client, "claude "+question.Feature)
	problem := ""
	defer func() { span.End(problem) }()

	reply, err := c.api.Messages.New(ctx, anthropic.MessageNewParams{
		Model:     claudeModel,
		MaxTokens: question.MaxTokens,
		System:    []anthropic.TextBlockParam{{Text: question.Instructions}},
		Messages:  []anthropic.MessageParam{anthropic.NewUserMessage(anthropic.NewTextBlock(question.Data))},
		OutputConfig: anthropic.OutputConfigParam{
			Effort: anthropic.OutputConfigEffortMedium,
			Format: anthropic.JSONOutputFormatParam{Schema: question.Schema},
		},
	})
	if err != nil {
		var refused *anthropic.Error
		if errors.As(err, &refused) {
			problem = fmt.Sprintf("status %d", refused.StatusCode)
			switch refused.StatusCode {
			case 400, 401, 403, 404, 413, 422, 429, 529: // Turned away before any work.
				c.settle(most, 0)
				return false, fmt.Errorf("Claude answered with status %d", refused.StatusCode)
			}
			c.settle(most, most) // It may have been billed.
			return true, fmt.Errorf("Claude answered with status %d", refused.StatusCode)
		}
		// It may have been answered and billed, so the most it can cost stays.
		problem = "no reply"
		c.settle(most, most)
		return true, errors.New("no reply from Claude")
	}
	usage := reply.Usage
	cost := usage.InputTokens*claudeInputPrice + (usage.CacheCreationInputTokens+usage.CacheReadInputTokens)*claudeCachePrice + usage.OutputTokens*claudeOutputPrice
	span.Set("gen_ai.usage.input_tokens", int(usage.InputTokens))
	span.Set("gen_ai.usage.output_tokens", int(usage.OutputTokens))
	c.settle(most, cost)
	if reply.StopReason != anthropic.StopReasonEndTurn {
		problem = "stopped: " + string(reply.StopReason)
		return true, fmt.Errorf("%w (%s)", errClaudeAnswer, reply.StopReason)
	}
	text := ""
	for _, block := range reply.Content {
		if part, ok := block.AsAny().(anthropic.TextBlock); ok {
			text = part.Text
		}
	}
	if json.Unmarshal([]byte(text), answer) != nil {
		problem = "not the JSON asked for"
		return true, errClaudeAnswer
	}
	return true, nil
}

// claudeStatus is what the admin page shows, or nil without a key.
func claudeStatus() map[string]any {
	if claude == nil {
		return nil
	}
	claude.mu.Lock()
	defer claude.mu.Unlock()
	spend, err := claude.spendLocked()
	if err != nil {
		return map[string]any{"problem": "claude_spend.json can't be read, so Claude is paused."}
	}
	return map[string]any{"month": spend.Month, "spent": float64(spend.Spent) / 1e6, "limit": float64(claude.limit) / 1e6, "calls": spend.Calls}
}

// claudeFailed answers a visitor whose request to Claude didn't work out.
func claudeFailed(w http.ResponseWriter, feature string, err error) {
	log.Printf("Claude, %s: %v", feature, err)
	switch {
	case errors.Is(err, errClaudeLimit):
		jsonError(w, "This has been used so much that it is paused until next month.", http.StatusServiceUnavailable)
	case errors.Is(err, errClaudeAnswer):
		jsonError(w, "That didn't give a usable result. Please try again.", http.StatusBadGateway)
	default:
		jsonError(w, "This isn't available right now. Try again later.", http.StatusServiceUnavailable)
	}
}
