package egress

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/forgen-team/atlas/internal/i18n"
	"os"
	"sync"
	"time"

	"github.com/forgen-team/atlas/internal/llm"
	"github.com/forgen-team/atlas/internal/redact"
	"github.com/forgen-team/atlas/internal/secrets"
)

// Client sends one workspace's LLM calls. Build it with New; the zero Base
// would disable everything.
type Client struct {
	DB *sql.DB
	// Secrets resolves the stored API key / gateway token (nil = env only).
	Secrets *secrets.Store
	// Base carries the machine-level knobs (claude binary, temp dir, timeouts,
	// HTTP client, env keys). Provider, models and caps come from the workspace.
	Base llm.Config
	// Now is for tests. nil = time.Now.
	Now func() time.Time
}

// New returns a client whose machine-level knobs come from the ATLAS_LLM_* env.
func New(db *sql.DB, store *secrets.Store) *Client {
	return &Client{DB: db, Secrets: store, Base: llm.FromEnv(os.Getenv)}
}

// Request is an LLM request plus the evidence ids it carries (for egress_log).
type Request struct {
	llm.Request
	EvidenceIDs []string
}

// Complete sends req through the workspace's provider. Errors: llm.ErrDisabled
// (provider none or point off — no network), ErrConsentRequired, llm.ErrBudget,
// redact.ErrDenied / redact.ErrTooLarge (nothing sent), llm.ErrUnavailable, or
// any other provider failure. Every request that left the machine is recorded,
// also on failure.
func (c *Client) Complete(ctx context.Context, req Request) (llm.Result, error) {
	s, err := Load(ctx, c.DB)
	if err != nil {
		return llm.Result{}, err
	}
	if !knownPoint(req.Point) {
		return llm.Result{}, fmt.Errorf("egress: unknown point %q", req.Point)
	}
	if !s.Enabled(req.Point) {
		return llm.Result{}, llm.ErrDisabled
	}
	if GatewayRefused(s) {
		return llm.Result{}, llm.ErrGatewayRefused // the build, not a missing consent, is why
	}
	if err := c.checkConsentAndBudget(ctx, s); err != nil {
		return llm.Result{}, err
	}
	router, err := c.router(ctx, s)
	if err != nil {
		return llm.Result{}, err
	}
	st := &sendState{deny: s.Denylist()}
	res, err := router.Complete(context.WithValue(ctx, stateKey{}, st), req.Request)
	if res.Call.ID == "" {
		return res, err // nothing was sent
	}
	// Record even when the caller's context is done: the request did leave.
	if rerr := record(context.WithoutCancel(ctx), c.DB, res.Call, res.Text, st, Destination(s), req.EvidenceIDs); rerr != nil {
		return res, errors.Join(err, rerr)
	}
	return res, err
}

func (c *Client) checkConsentAndBudget(ctx context.Context, s Settings) error {
	consent, err := LoadConsent(ctx, c.DB)
	if err != nil {
		return err
	}
	if !consent.Valid(s) {
		return ErrConsentRequired
	}
	calls, cost, err := Today(ctx, c.DB, c.now())
	if err != nil {
		return err
	}
	if (s.MaxCallsPerDay > 0 && calls >= s.MaxCallsPerDay) || (s.MaxUSDPerDay > 0 && cost >= s.MaxUSDPerDay) {
		return i18n.Errorf("srv.egress.budget", llm.ErrBudget, calls, cost, s.MaxCallsPerDay, s.MaxUSDPerDay)
	}
	return nil
}

func (c *Client) now() time.Time {
	if c.Now != nil {
		return c.Now()
	}
	return time.Now()
}

// Denylist is the redact form of the stored list.
func (s Settings) Denylist() redact.Denylist {
	return redact.Denylist{Paths: s.Deny.Paths, Channels: s.Deny.Channels, ProjectKeys: s.Deny.ProjectKeys, MaxBytes: s.Deny.MaxBytes}
}

// Config is the llm.Config for these settings on top of base (no secrets resolved).
func (s Settings) Config(base llm.Config) llm.Config {
	cfg := base
	cfg.Provider = s.Effective()
	cfg.PointProvider, cfg.Models = map[llm.Point]string{}, map[llm.Point]string{}
	for _, p := range llm.Points {
		if !s.Points[p].Enabled || s.EnvPointsOff[p] {
			cfg.PointProvider[p] = llm.ProviderNone
		}
		cfg.Models[p] = s.Model(p)
	}
	if u := s.gatewayURL(); u != "" {
		cfg.GatewayURL = u
	}
	// Caps are counted from llm_calls (they survive restarts), not in the router.
	cfg.MaxCallsPerDay, cfg.MaxCostUSDPerDay = 0, 0
	cfg.BeforeSend = beforeSend
	return cfg
}

func (c *Client) config(ctx context.Context, s Settings) (llm.Config, error) {
	cfg := s.Config(c.Base)
	for _, sec := range []struct {
		id  string
		dst *string
	}{{s.AnthropicKeyID, &cfg.AnthropicAPIKey}, {s.GatewayTokenID, &cfg.GatewayToken}} {
		if sec.id == "" {
			continue
		}
		if c.Secrets == nil {
			return cfg, errors.New("egress: a stored key is configured but no secret store was given")
		}
		v, err := c.Secrets.Resolve(ctx, c.DB, sec.id)
		if err != nil {
			return cfg, fmt.Errorf("%w: %v", llm.ErrUnavailable, err)
		}
		*sec.dst = v
	}
	return cfg, nil
}

// routers shares one llm.Router per distinct configuration, so concurrent
// clients of the same workspace share the claude CLI process slots.
var routers sync.Map // fingerprint → *llm.Router

func (c *Client) router(ctx context.Context, s Settings) (*llm.Router, error) {
	cfg, err := c.config(ctx, s)
	if err != nil {
		return nil, err
	}
	key := fingerprint(cfg)
	if r, ok := routers.Load(key); ok {
		return r.(*llm.Router), nil
	}
	r, err := llm.New(cfg)
	if err != nil {
		return nil, err
	}
	actual, _ := routers.LoadOrStore(key, r)
	return actual.(*llm.Router), nil
}

// fingerprint identifies a configuration without keeping secrets in clear.
func fingerprint(cfg llm.Config) string {
	b, err := json.Marshal(struct {
		P, AK, AB, GU, GT, GA, Bin, Tmp string
		PP, M                           map[llm.Point]string
		N                               int
		T, RD, RM                       time.Duration
		Pr                              map[string]llm.Price
	}{cfg.Provider, cfg.AnthropicAPIKey, cfg.AnthropicBaseURL, cfg.GatewayURL, cfg.GatewayToken, cfg.GatewayApp, cfg.ClaudeBin, cfg.TempBase,
		cfg.PointProvider, cfg.Models, cfg.CLIConcurrency, cfg.Timeout, cfg.RetryDelay, cfg.RetryMaxWait, cfg.Prices})
	if err != nil {
		b = []byte(fmt.Sprint(time.Now().UnixNano())) // unreachable for these types; never share then
	}
	sum := sha256.Sum256(append(b, fmt.Sprintf("|%p", cfg.HTTPClient)...))
	return hex.EncodeToString(sum[:])
}

type stateKey struct{}

// sendState carries the per-call deny list in, and the masked payload and
// report out of, the BeforeSend hook.
type sendState struct {
	deny    redact.Denylist
	payload string
	report  redact.Report
}

// beforeSend masks System and User with redact.Outbound and keeps the final
// payload for egress_log. A request that did not come through Client is refused.
func beforeSend(ctx context.Context, req llm.Request) (llm.Request, error) {
	st, ok := ctx.Value(stateKey{}).(*sendState)
	if !ok {
		return req, errors.New("egress: request did not come through egress.Client")
	}
	system, rs, err := redact.Outbound(req.System, st.deny)
	if err != nil {
		return req, err
	}
	user, ru, err := redact.Outbound(req.User, st.deny)
	if err != nil {
		return req, err
	}
	payload := Payload(system, user)
	limit := st.deny.MaxBytes
	if limit <= 0 {
		limit = redact.MaxOutboundBytes
	}
	if len(payload) > limit {
		return req, fmt.Errorf("%w: %d > %d bytes", redact.ErrTooLarge, len(payload), limit)
	}
	req.System, req.User = system, user
	st.payload, st.report = payload, mergeReports(rs, ru, len(payload))
	return req, nil
}

// Payload is the text egress_log hashes: the masked system prompt and user
// message joined by a blank line.
func Payload(system, user string) string { return system + "\n\n" + user }

func mergeReports(a, b redact.Report, bytes int) redact.Report {
	out := redact.Report{Counts: map[string]int{}, Markers: a.Markers + b.Markers, Total: a.Total + b.Total, Bytes: bytes}
	for _, r := range []redact.Report{a, b} {
		for k, n := range r.Counts {
			out.Counts[k] += n
		}
	}
	return out
}
