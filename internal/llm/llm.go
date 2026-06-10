// Package llm abstracts model providers behind a single Complete call.
// The Anthropic client is implemented with net/http directly — no SDK —
// keeping the module at zero third-party dependencies.
package llm

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"time"
)

// Request is a minimal chat completion request.
type Request struct {
	System    string
	Messages  []Message
	MaxTokens int
}

type Message struct {
	Role    string `json:"role"` // "user" | "assistant"
	Content string `json:"content"`
}

// Provider is the only seam between the harness and a model backend.
type Provider interface {
	Complete(ctx context.Context, req Request) (string, error)
	Name() string
}

// --- Anthropic ---

type Anthropic struct {
	APIKey string
	Model  string
	HTTP   *http.Client
}

func NewAnthropic(apiKey, model string) *Anthropic {
	return &Anthropic{
		APIKey: apiKey,
		Model:  model,
		HTTP:   &http.Client{Timeout: 120 * time.Second},
	}
}

func (a *Anthropic) Name() string { return "anthropic/" + a.Model }

type anthropicReq struct {
	Model     string    `json:"model"`
	MaxTokens int       `json:"max_tokens"`
	System    string    `json:"system,omitempty"`
	Messages  []Message `json:"messages"`
}

type anthropicResp struct {
	Content []struct {
		Type string `json:"type"`
		Text string `json:"text"`
	} `json:"content"`
	Error *struct {
		Message string `json:"message"`
	} `json:"error"`
}

func (a *Anthropic) Complete(ctx context.Context, req Request) (string, error) {
	maxTokens := req.MaxTokens
	if maxTokens == 0 {
		maxTokens = 4096
	}
	body, err := json.Marshal(anthropicReq{
		Model:     a.Model,
		MaxTokens: maxTokens,
		System:    req.System,
		Messages:  req.Messages,
	})
	if err != nil {
		return "", err
	}

	// Bounded retry on transient failures; deterministic backoff.
	var lastErr error
	for attempt := 0; attempt < 3; attempt++ {
		if attempt > 0 {
			select {
			case <-ctx.Done():
				return "", ctx.Err()
			case <-time.After(time.Duration(attempt) * 2 * time.Second):
			}
		}
		httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost,
			"https://api.anthropic.com/v1/messages", bytes.NewReader(body))
		if err != nil {
			return "", err
		}
		httpReq.Header.Set("content-type", "application/json")
		httpReq.Header.Set("x-api-key", a.APIKey)
		httpReq.Header.Set("anthropic-version", "2023-06-01")

		resp, err := a.HTTP.Do(httpReq)
		if err != nil {
			lastErr = err
			continue
		}
		raw, err := io.ReadAll(resp.Body)
		resp.Body.Close()
		if err != nil {
			lastErr = err
			continue
		}
		if resp.StatusCode == 429 || resp.StatusCode >= 500 {
			lastErr = fmt.Errorf("anthropic: status %d: %s", resp.StatusCode, raw)
			continue
		}
		var parsed anthropicResp
		if err := json.Unmarshal(raw, &parsed); err != nil {
			return "", fmt.Errorf("anthropic: bad response: %w", err)
		}
		if parsed.Error != nil {
			return "", fmt.Errorf("anthropic: %s", parsed.Error.Message)
		}
		var out string
		for _, c := range parsed.Content {
			if c.Type == "text" {
				out += c.Text
			}
		}
		return out, nil
	}
	return "", fmt.Errorf("anthropic: retries exhausted: %w", lastErr)
}

// --- Scripted (offline demo / tests) ---

// Scripted replays a fixed sequence of responses. It lets the full harness
// run end-to-end with no network, which keeps the orchestrator testable.
type Scripted struct {
	Responses []string
	i         int
}

func (s *Scripted) Name() string { return "scripted" }

func (s *Scripted) Complete(_ context.Context, _ Request) (string, error) {
	if s.i >= len(s.Responses) {
		return "", fmt.Errorf("scripted: out of responses (asked for #%d)", s.i+1)
	}
	r := s.Responses[s.i]
	s.i++
	return r, nil
}
