package llm

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"
)

const (
	anthropicDefaultURL = "https://api.anthropic.com"
	anthropicVersion    = "2023-06-01"
	defaultMaxTokens    = 4096
)

// anthropicProvider calls the Messages API (no streaming).
type anthropicProvider struct {
	apiKey string
	url    string
	client *http.Client
	retry  retryPolicy
}

func newAnthropic(cfg Config) *anthropicProvider {
	base := strings.TrimRight(cfg.AnthropicBaseURL, "/")
	if base == "" {
		base = anthropicDefaultURL
	}
	return &anthropicProvider{apiKey: cfg.AnthropicAPIKey, url: base + "/v1/messages",
		client: httpClientOr(cfg.HTTPClient), retry: retryPolicyOf(cfg)}
}

func httpClientOr(c *http.Client) *http.Client {
	if c != nil {
		return c
	}
	return &http.Client{} // no overall timeout: the call context bounds it
}

// retryPolicyOf fills the retry defaults: RetryDelay 1s, RetryMaxWait 60s.
func retryPolicyOf(cfg Config) retryPolicy {
	p := retryPolicy{Delay: cfg.RetryDelay, MaxWait: cfg.RetryMaxWait}
	if p.Delay <= 0 {
		p.Delay = time.Second
	}
	if p.MaxWait <= 0 {
		p.MaxWait = time.Minute
	}
	return p
}

type anthropicBody struct {
	Model     string             `json:"model"`
	MaxTokens int                `json:"max_tokens"`
	System    []anthropicSystem  `json:"system,omitempty"`
	Messages  []anthropicMessage `json:"messages"`
}

type anthropicSystem struct {
	Type         string            `json:"type"`
	Text         string            `json:"text"`
	CacheControl map[string]string `json:"cache_control,omitempty"`
}

type anthropicMessage struct {
	Role    string `json:"role"`
	Content string `json:"content"`
}

type anthropicResponse struct {
	Model   string `json:"model"`
	Content []struct {
		Type string `json:"type"`
		Text string `json:"text"`
	} `json:"content"`
	Usage struct {
		InputTokens         int `json:"input_tokens"`
		OutputTokens        int `json:"output_tokens"`
		CacheReadTokens     int `json:"cache_read_input_tokens"`
		CacheCreationTokens int `json:"cache_creation_input_tokens"`
	} `json:"usage"`
}

func (p *anthropicProvider) complete(ctx context.Context, req Request) (reply, error) {
	if p.apiKey == "" {
		return reply{}, fmt.Errorf("%w: anthropic: ANTHROPIC_API_KEY is not set", ErrUnavailable)
	}
	if strings.TrimSpace(req.User) == "" {
		return reply{}, errors.New("anthropic: empty prompt")
	}
	body := anthropicBody{Model: req.Model, MaxTokens: req.MaxTokens,
		Messages: []anthropicMessage{{Role: "user", Content: req.User}}}
	if body.MaxTokens <= 0 {
		body.MaxTokens = defaultMaxTokens
	}
	if req.System != "" { // the fixed prefix is cached (DESIGN §6.3)
		body.System = []anthropicSystem{{Type: "text", Text: req.System, CacheControl: map[string]string{"type": "ephemeral"}}}
	}
	payload, err := json.Marshal(body)
	if err != nil {
		return reply{}, err
	}
	headers := map[string]string{"x-api-key": p.apiKey, "anthropic-version": anthropicVersion}
	status, data, err := httpPost(ctx, p.client, p.url, headers, payload, p.retry)
	if err != nil {
		return reply{}, fmt.Errorf("anthropic: request failed: %w", err)
	}
	if status != http.StatusOK {
		return reply{Raw: string(data)}, anthropicStatusError(status, data)
	}
	return parseAnthropic(data)
}

func anthropicStatusError(status int, body []byte) error {
	var e struct {
		Error struct {
			Type    string `json:"type"`
			Message string `json:"message"`
		} `json:"error"`
	}
	msg := trimBody(body)
	if json.Unmarshal(body, &e) == nil && e.Error.Message != "" {
		msg = e.Error.Type + ": " + e.Error.Message
	}
	if le := limitError(msg, time.Now()); le != nil {
		return fmt.Errorf("%w (anthropic: HTTP %d)", le, status) // not retried: it lasts until the reset
	}
	if status == http.StatusUnauthorized || status == http.StatusForbidden {
		return fmt.Errorf("%w: anthropic: HTTP %d: %s", ErrUnavailable, status, msg)
	}
	if status == http.StatusTooManyRequests {
		return fmt.Errorf("%w: anthropic: HTTP %d: %s", ErrBusy, status, msg)
	}
	return fmt.Errorf("anthropic: HTTP %d: %s", status, msg)
}

func parseAnthropic(data []byte) (reply, error) {
	var r anthropicResponse
	if err := json.Unmarshal(data, &r); err != nil {
		return reply{Raw: string(data)}, fmt.Errorf("anthropic: invalid response: %w", err)
	}
	var text strings.Builder
	for _, c := range r.Content {
		if c.Type == "text" {
			text.WriteString(c.Text)
		}
	}
	return reply{
		Text: text.String(), Model: r.Model, Raw: string(data),
		InputTokens:     r.Usage.InputTokens + r.Usage.CacheCreationTokens,
		OutputTokens:    r.Usage.OutputTokens,
		CacheReadTokens: r.Usage.CacheReadTokens,
	}, nil
}
