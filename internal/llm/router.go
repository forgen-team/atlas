package llm

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"time"
)

// reply is what a provider returns.
type reply struct {
	Text            string
	Model           string // the model that answered ("" = the requested one)
	InputTokens     int    // incl. cache-creation tokens
	OutputTokens    int
	CacheReadTokens int
	CostUSD         float64 // provider-reported cost; 0 = use the price table
	Raw             string
}

// provider sends one request. req.Model is always set.
type provider interface {
	complete(ctx context.Context, req Request) (reply, error)
}

// refused sends nothing (a provider this build does not have).
type refused struct{}

func (refused) complete(context.Context, Request) (reply, error) { return reply{}, ErrGatewayRefused }

// Router sends requests to the provider configured for their point.
type Router struct {
	cfg    Config
	budget *budget
	// providers holds only the providers some point actually uses; "none" has
	// no entry, so a none-only router owns no HTTP client and starts no process.
	providers map[string]provider
}

// New builds a Router. Providers are constructed only when a point uses them.
func New(cfg Config) (*Router, error) {
	if err := cfg.validate(); err != nil {
		return nil, err
	}
	r := &Router{cfg: cfg, budget: newBudget(cfg), providers: map[string]provider{}}
	for _, p := range Points {
		name := cfg.providerFor(p)
		if name == ProviderNone || r.providers[name] != nil {
			continue
		}
		r.providers[name] = newProvider(name, cfg)
	}
	return r, nil
}

func newProvider(name string, cfg Config) provider {
	switch name {
	case ProviderAnthropic:
		return newAnthropic(cfg)
	case ProviderGateway:
		if !GatewayInBuild { // New refuses it first (validate); never build one here
			return refused{}
		}
		return newGateway(cfg)
	default:
		return newClaudeCLI(cfg)
	}
}

// Spent is today's call count and API-equivalent cost.
func (r *Router) Spent() (calls int, costUSD float64) { return r.budget.snapshot() }

// Enabled reports whether point p has a provider other than none.
func (r *Router) Enabled(p Point) bool { return r.cfg.providerFor(p) != ProviderNone }

// Complete runs one call. Errors: ErrDisabled, ErrBudget, ErrUnavailable
// (wrapped; use errors.Is), or any other failure. Result.Call is filled
// whenever a request was actually attempted.
func (r *Router) Complete(ctx context.Context, req Request) (Result, error) {
	if _, ok := defaultModels[req.Point]; !ok {
		return Result{}, fmt.Errorf("llm: unknown point %q", req.Point)
	}
	name := r.cfg.providerFor(req.Point)
	if name == ProviderNone {
		return Result{}, ErrDisabled
	}
	if req.Model == "" {
		req.Model = r.cfg.ModelFor(req.Point)
	}
	if req.JSON {
		req.System = withJSONInstruction(req.System)
	}
	if err := r.budget.reserve(); err != nil {
		return Result{}, err
	}
	sent, err := r.applyHook(ctx, req)
	if err != nil {
		r.budget.release()
		return Result{}, err
	}
	return r.send(ctx, name, sent)
}

func (r *Router) applyHook(ctx context.Context, req Request) (Request, error) {
	if r.cfg.BeforeSend == nil {
		return req, nil
	}
	out, err := r.cfg.BeforeSend(ctx, req)
	if err != nil {
		return req, fmt.Errorf("llm: before-send hook: %w", err)
	}
	if out.Point == "" {
		out.Point = req.Point
	}
	if out.Model == "" {
		out.Model = req.Model
	}
	return out, nil
}

// send runs the provider and builds the Call record.
func (r *Router) send(ctx context.Context, name string, req Request) (Result, error) {
	call := Call{ID: newID(), Point: req.Point, Provider: name, Model: req.Model, At: r.cfg.now()}
	timeout := req.Timeout
	if timeout <= 0 {
		timeout = r.cfg.timeout()
	}
	req.Timeout = timeout
	ctx, cancel := context.WithTimeout(ctx, timeout+queueWait(r.cfg, name, req.Point))
	defer cancel()
	rep, err := r.providers[name].complete(ctx, req)
	call.Raw = rep.Raw
	if rep.Model != "" {
		call.Model = rep.Model
	}
	call.InputTokens, call.OutputTokens, call.CacheReadTokens = rep.InputTokens, rep.OutputTokens, rep.CacheReadTokens
	call.CostUSD = rep.CostUSD
	if call.CostUSD == 0 {
		call.CostUSD = r.cfg.cost(call.Model, rep.InputTokens, rep.OutputTokens, rep.CacheReadTokens)
	}
	r.budget.addCost(call.CostUSD)
	if err != nil {
		call.Error = err.Error()
		return Result{Call: call}, err
	}
	call.OK = true
	return Result{Text: rep.Text, Call: call}, nil
}

func newID() string {
	var b [8]byte
	if _, err := rand.Read(b[:]); err != nil {
		return fmt.Sprintf("call-%d", time.Now().UnixNano())
	}
	return hex.EncodeToString(b[:])
}

const jsonInstruction = "Respond with a single valid JSON value only. No prose, no markdown code fences."

func withJSONInstruction(system string) string {
	if system == "" {
		return jsonInstruction
	}
	return system + "\n\n" + jsonInstruction
}
