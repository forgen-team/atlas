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

// gatewayBackgroundWait is extra client-side time for background calls, whose
// gateway timeout starts only after a slot is granted (punisher uses 300s).
const gatewayBackgroundWait = 300 * time.Second

// queueWait is the extra deadline a call gets for waiting in the gateway queue.
func queueWait(name string, p Point) time.Duration {
	if name == ProviderGateway && gatewayPriority(p) == "background" {
		return gatewayBackgroundWait
	}
	return 0
}

// gatewayProvider calls the Witems claude-gateway (POST /v1/complete), which
// runs the host's logged-in Claude CLI.
type gatewayProvider struct {
	url        string
	token      string
	app        string // X-Witems-App; "" = not sent
	client     *http.Client
	retryDelay time.Duration
}

func newGateway(cfg Config) *gatewayProvider {
	return &gatewayProvider{url: strings.TrimRight(cfg.GatewayURL, "/"), token: cfg.GatewayToken,
		app: strings.TrimSpace(cfg.GatewayApp), client: httpClientOr(cfg.HTTPClient), retryDelay: retryDelayOr(cfg.RetryDelay)}
}

type gatewayBody struct {
	System     string `json:"system,omitempty"`
	Prompt     string `json:"prompt"`
	Model      string `json:"model,omitempty"`
	MaxTurns   int    `json:"maxTurns"`
	TimeoutSec int    `json:"timeoutSec,omitempty"`
	JSONMode   bool   `json:"jsonMode,omitempty"`
	Priority   string `json:"priority,omitempty"`
}

type gatewayResponse struct {
	Text  string `json:"text"`
	Model string `json:"model"`
	Usage *struct {
		InputTokens         int `json:"inputTokens"`
		OutputTokens        int `json:"outputTokens"`
		CacheReadTokens     int `json:"cacheReadInputTokens"`
		CacheCreationTokens int `json:"cacheCreationInputTokens"`
	} `json:"usage"`
}

// gatewayModel maps a model id onto the alias the gateway's `claude --model` takes.
func gatewayModel(model string) string {
	lower := strings.ToLower(model)
	for _, alias := range []string{"opus", "sonnet", "haiku"} {
		if strings.Contains(lower, alias) {
			return alias
		}
	}
	return model
}

// gatewayPriority: bulk narration (L1..L5, L9, L10) is background so it never starves
// interactive questions (L6..L8).
func gatewayPriority(p Point) string {
	switch p {
	case L1, L2, L3, L4, L5, L9, L10:
		return "background"
	default:
		return "interactive"
	}
}

func (p *gatewayProvider) complete(ctx context.Context, req Request) (reply, error) {
	if p.url == "" {
		return reply{}, fmt.Errorf("%w: gateway: CLAUDE_GATEWAY_URL is not set", ErrUnavailable)
	}
	if strings.TrimSpace(req.User) == "" {
		return reply{}, errors.New("gateway: empty prompt")
	}
	body := gatewayBody{System: req.System, Prompt: req.User, Model: gatewayModel(req.Model),
		MaxTurns: 1, Priority: gatewayPriority(req.Point)}
	if req.Timeout > 0 {
		body.TimeoutSec = int((req.Timeout + time.Second - 1) / time.Second)
	}
	payload, err := json.Marshal(body)
	if err != nil {
		return reply{}, err
	}
	headers := map[string]string{"X-Internal-Token": p.token, "X-Priority": body.Priority}
	if p.app != "" {
		headers["X-Witems-App"] = p.app
	}
	status, data, err := httpPost(ctx, p.client, p.url+"/v1/complete", headers, payload, p.retryDelay)
	if err != nil {
		return reply{}, gatewayTransportError(ctx, err)
	}
	if status != http.StatusOK {
		return reply{Raw: string(data)}, gatewayStatusError(status, data)
	}
	return parseGateway(data)
}

func gatewayTransportError(ctx context.Context, err error) error {
	if ctx.Err() != nil {
		return fmt.Errorf("gateway: %w", ctx.Err())
	}
	return fmt.Errorf("%w: gateway unreachable: %v", ErrUnavailable, err)
}

func gatewayStatusError(status int, body []byte) error {
	var e struct {
		Error struct {
			Code    string `json:"code"`
			Message string `json:"message"`
		} `json:"error"`
	}
	msg := trimBody(body)
	if json.Unmarshal(body, &e) == nil && e.Error.Code != "" {
		msg = e.Error.Code + ": " + e.Error.Message
	}
	switch e.Error.Code {
	case "claude_not_logged_in", "claude_unavailable", "unauthorized":
		return fmt.Errorf("%w: gateway: HTTP %d: %s", ErrUnavailable, status, msg)
	}
	if status == http.StatusUnauthorized || status == http.StatusForbidden {
		return fmt.Errorf("%w: gateway: HTTP %d: %s", ErrUnavailable, status, msg)
	}
	return fmt.Errorf("gateway: HTTP %d: %s", status, msg)
}

func parseGateway(data []byte) (reply, error) {
	var r gatewayResponse
	if err := json.Unmarshal(data, &r); err != nil {
		return reply{Raw: string(data)}, fmt.Errorf("gateway: invalid response: %w", err)
	}
	out := reply{Text: r.Text, Model: r.Model, Raw: string(data)}
	if u := r.Usage; u != nil {
		out.InputTokens, out.OutputTokens, out.CacheReadTokens = u.InputTokens+u.CacheCreationTokens, u.OutputTokens, u.CacheReadTokens
	}
	return out, nil
}
