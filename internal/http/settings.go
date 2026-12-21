package httpapi

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log"
	"net/http"
	"os"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"

	"github.com/forgen-team/atlas/internal/egress"
	"github.com/forgen-team/atlas/internal/evidence"
	"github.com/forgen-team/atlas/internal/llm"
	"github.com/forgen-team/atlas/internal/outlang"
	"github.com/forgen-team/atlas/internal/redact"
	"github.com/forgen-team/atlas/internal/secrets"
	"github.com/forgen-team/atlas/internal/workspace"
)

// settingsRoutes mounts the LLM / outbound-data settings under /v1/workspaces/{ws}:
//
//	GET|PUT /settings/llm          provider, points, caps, do-not-send list (keys: hint only)
//	POST    /settings/llm/test     one harmless L8 call ("say ok") through the real path
//	POST    /egress/preview        {point, evidenceIds[] | sample} → what would be sent
//	POST|DELETE /egress/consent    record / revoke consent
//	GET     /egress?from=&to=[&format=csv]   the outbound log by local day
//	DELETE  /                      delete the workspace (danger zone)
func settingsRoutes(r chi.Router, m *workspace.Manager) {
	r.Get("/settings/llm", withWorkspace(m, getLLMSettings))
	r.Put("/settings/llm", withWorkspace(m, putLLMSettings))
	r.Post("/settings/llm/test", withWorkspace(m, testLLM))
	r.Post("/egress/preview", withWorkspace(m, previewEgress))
	r.Post("/egress/consent", withWorkspace(m, giveConsent))
	r.Delete("/egress/consent", withWorkspace(m, func(w http.ResponseWriter, req *http.Request, ws *workspace.Workspace) {
		if err := egress.Revoke(req.Context(), ws.DB()); err != nil {
			respond(w, 0, nil, err)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	}))
	r.Get("/egress", withWorkspace(m, listEgress))
	r.Delete("/", func(w http.ResponseWriter, req *http.Request) {
		err := m.Delete(req.Context(), chi.URLParam(req, "ws"))
		if errors.Is(err, workspace.ErrNotFound) {
			writeError(w, http.StatusNotFound, err)
			return
		}
		if err != nil {
			respond(w, 0, nil, err)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	})
}

// llmStatus is GET /v1/llm/status: provider availability, no secrets.
func llmStatus(w http.ResponseWriter, req *http.Request) {
	writeJSON(w, http.StatusOK, egress.Status(req.Context(), llm.FromEnv(os.Getenv)))
}

// llmSecrets opens the data folder's secret store (a variable so tests can avoid the keychain).
var llmSecrets = secretStore

type pointView struct {
	Point        llm.Point `json:"point"`
	Label        string    `json:"label"`
	Model        string    `json:"model"`
	DefaultModel string    `json:"defaultModel"`
	Enabled      bool      `json:"enabled"`
	// Sends: the point would send now (egress Settings.Enabled — the
	// provider in effect is not none, the environment does not turn it off
	// and its switch is on). The screens grey out their AI buttons on it.
	Sends bool `json:"sends"`
}

type secretView struct {
	Set    bool   `json:"set"`
	Hint   string `json:"hint,omitempty"`
	Source string `json:"source,omitempty"` // stored | env
}

type llmSettingsView struct {
	Provider       string      `json:"provider"`
	Points         []pointView `json:"points"`
	MaxCallsPerDay int         `json:"maxCallsPerDay"`
	MaxUSDPerDay   float64     `json:"maxUsdPerDay"`
	Deny           egress.Deny `json:"deny"`
	GatewayURL     string      `json:"gatewayUrl"`
	AnthropicKey   secretView  `json:"anthropicKey"`
	GatewayToken   secretView  `json:"gatewayToken"`
	Destination    string      `json:"destination"`
	// EnvProvider is ATLAS_LLM_PROVIDER when set: it beats Provider (which
	// is still saved). Destination and ConsentValid are for it.
	EnvProvider string `json:"envProvider,omitempty"`
	// JourneyAutoLimit / JourneyRetryLimit: journeys narrated after one
	// collection and failed tries at the same input before automatic
	// narration skips a journey (the values in use, defaults filled).
	JourneyAutoLimit  int `json:"journeyAutoLimit"`
	JourneyRetryLimit int `json:"journeyRetryLimit"`
	// OutputLanguage is the language AI output is written in (en | ko):
	// ATLAS_OUTPUT_LANG, else the workspace setting, else ko for a workspace
	// made before the setting (outlang). Source says which one;
	// OutputLanguageSetting is the workspace's own choice (env left out),
	// what the settings form edits.
	OutputLanguage        outlang.Lang    `json:"outputLanguage"`
	OutputLanguageSetting outlang.Lang    `json:"outputLanguageSetting"`
	OutputLanguageSource  string          `json:"outputLanguageSource"`
	EnvOutputLanguage     outlang.Lang    `json:"envOutputLanguage,omitempty"`
	Consent               *egress.Consent `json:"consent"`
	ConsentValid          bool            `json:"consentValid"`
	Today                 struct {
		Calls   int     `json:"calls"`
		CostUSD float64 `json:"costUsd"`
	} `json:"today"`
}

func getLLMSettings(w http.ResponseWriter, req *http.Request, ws *workspace.Workspace) {
	view, err := llmView(req.Context(), ws.DB())
	respond(w, http.StatusOK, view, err)
}

func llmView(ctx context.Context, db *sql.DB) (llmSettingsView, error) {
	s, err := egress.Load(ctx, db)
	if err != nil {
		return llmSettingsView{}, err
	}
	consent, err := egress.LoadConsent(ctx, db)
	if err != nil {
		return llmSettingsView{}, err
	}
	lang, err := outlang.Resolve(ctx, db)
	if err != nil {
		return llmSettingsView{}, err
	}
	v := llmSettingsView{OutputLanguage: lang.Lang, OutputLanguageSetting: lang.Setting(), OutputLanguageSource: lang.Source, EnvOutputLanguage: lang.Env, Provider: s.Provider, MaxCallsPerDay: s.MaxCallsPerDay, MaxUSDPerDay: s.MaxUSDPerDay, Deny: s.Deny,
		GatewayURL: s.GatewayURL, Destination: egress.Destination(s), EnvProvider: s.EnvProvider, Consent: consent, ConsentValid: consent.Valid(s),
		JourneyAutoLimit: s.JourneyAuto(), JourneyRetryLimit: s.JourneyRetry(),
		AnthropicKey: secretOf(s.AnthropicKeyID, s.AnthropicKeyHint, "ANTHROPIC_API_KEY"),
		GatewayToken: secretOf(s.GatewayTokenID, s.GatewayTokenHint, "WITEMS_INTERNAL_TOKEN")}
	for _, p := range llm.Points {
		v.Points = append(v.Points, pointView{Point: p, Label: egress.PointLabel(p), Model: s.Model(p),
			DefaultModel: llm.Config{}.ModelFor(p), Enabled: s.Points[p].Enabled, Sends: s.Enabled(p)})
	}
	v.Today.Calls, v.Today.CostUSD, err = egress.Today(ctx, db, time.Now())
	return v, err
}

// secretOf shows whether a key is set and its last 4 characters, never the value.
func secretOf(credID, hint, envVar string) secretView {
	if credID != "" {
		return secretView{Set: true, Hint: hint, Source: "stored"}
	}
	if v := os.Getenv(envVar); v != "" {
		return secretView{Set: true, Hint: secrets.Hint(v), Source: "env"}
	}
	return secretView{}
}

type llmSettingsBody struct {
	Provider       string      `json:"provider"`
	Points         []pointView `json:"points"`
	MaxCallsPerDay int         `json:"maxCallsPerDay"`
	MaxUSDPerDay   float64     `json:"maxUsdPerDay"`
	Deny           egress.Deny `json:"deny"`
	GatewayURL     string      `json:"gatewayUrl"`
	// Omitted (nil) keeps the stored value.
	JourneyAutoLimit  *int `json:"journeyAutoLimit"`
	JourneyRetryLimit *int `json:"journeyRetryLimit"`
	// OutputLanguage (en | ko); omitted keeps the stored value.
	OutputLanguage *string `json:"outputLanguage"`
	// Write-only: a new value replaces the stored one; Clear* removes it.
	AnthropicAPIKey   string `json:"anthropicApiKey"`
	ClearAnthropicKey bool   `json:"clearAnthropicKey"`
	GatewayToken      string `json:"gatewayToken"`
	ClearGatewayToken bool   `json:"clearGatewayToken"`
}

func putLLMSettings(w http.ResponseWriter, req *http.Request, ws *workspace.Workspace) {
	var body llmSettingsBody
	if !decode(w, req, &body) {
		return
	}
	ctx, db := req.Context(), ws.DB()
	s, err := egress.Load(ctx, db)
	if err != nil {
		respond(w, 0, nil, err)
		return
	}
	first := s.Provider == llm.ProviderNone
	applyBody(&s, body)
	if first && s.Provider != llm.ProviderNone {
		// Choosing a provider for the first time: Opus tasks start off unless the client set them (R7 N17, same rule as the settings screen).
		set := map[llm.Point]bool{}
		for _, p := range body.Points {
			set[p.Point] = true
		}
		s.DisableCostlyExcept(set)
	}
	if err := s.Validate(); err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	var lang outlang.Lang
	if body.OutputLanguage != nil {
		if lang, err = outlang.Parse(*body.OutputLanguage); err != nil {
			writeError(w, http.StatusBadRequest, err)
			return
		}
	}
	if err := saveSecrets(ctx, db, &s, body); err != nil {
		respond(w, 0, nil, err)
		return
	}
	if err := egress.Save(ctx, db, s); err != nil {
		respond(w, 0, nil, err)
		return
	}
	if lang != "" {
		if err := outlang.Save(ctx, db, lang); err != nil {
			respond(w, 0, nil, err)
			return
		}
	}
	getLLMSettings(w, req, ws)
}

func applyBody(s *egress.Settings, body llmSettingsBody) {
	s.Provider = strings.ToLower(strings.TrimSpace(body.Provider))
	for _, p := range body.Points {
		model := strings.TrimSpace(p.Model)
		if model == (llm.Config{}).ModelFor(p.Point) {
			model = "" // keep following the default
		}
		s.Points[p.Point] = egress.PointSetting{Enabled: p.Enabled, Model: model}
	}
	s.MaxCallsPerDay, s.MaxUSDPerDay, s.GatewayURL = body.MaxCallsPerDay, body.MaxUSDPerDay, strings.TrimSpace(body.GatewayURL)
	s.Deny = egress.Deny{Paths: cleanList(body.Deny.Paths), Channels: cleanList(body.Deny.Channels),
		ProjectKeys: cleanList(body.Deny.ProjectKeys), MaxBytes: body.Deny.MaxBytes}
	if body.JourneyAutoLimit != nil {
		s.JourneyAutoLimit = *body.JourneyAutoLimit
	}
	if body.JourneyRetryLimit != nil {
		s.JourneyRetryLimit = *body.JourneyRetryLimit
	}
}

func cleanList(in []string) []string {
	out := []string{}
	for _, v := range in {
		if v = strings.TrimSpace(v); v != "" {
			out = append(out, v)
		}
	}
	return out
}

// saveSecrets stores new keys in the secret store and drops replaced ones.
func saveSecrets(ctx context.Context, db *sql.DB, s *egress.Settings, body llmSettingsBody) error {
	for _, sec := range []struct {
		kind, value string
		clear       bool
		id, hint    *string
	}{
		{"anthropic_api_key", strings.TrimSpace(body.AnthropicAPIKey), body.ClearAnthropicKey, &s.AnthropicKeyID, &s.AnthropicKeyHint},
		{"gateway_token", strings.TrimSpace(body.GatewayToken), body.ClearGatewayToken, &s.GatewayTokenID, &s.GatewayTokenHint},
	} {
		if !sec.clear && sec.value == "" {
			continue
		}
		store, err := llmSecrets(db)
		if err != nil {
			return err
		}
		if *sec.id != "" {
			if err := store.Delete(ctx, db, *sec.id); err != nil && !errors.Is(err, sql.ErrNoRows) {
				return fmt.Errorf("remove old %s: %w", sec.kind, err)
			}
			*sec.id, *sec.hint = "", ""
		}
		if sec.value == "" {
			continue
		}
		cred, err := store.Save(ctx, db, sec.kind, "LLM "+sec.kind, sec.value, "")
		if err != nil {
			return fmt.Errorf("save %s: %w", sec.kind, err)
		}
		*sec.id, *sec.hint = cred.ID, cred.Hint
	}
	return nil
}

func previewEgress(w http.ResponseWriter, req *http.Request, ws *workspace.Workspace) {
	var body egress.PreviewRequest
	if !decode(w, req, &body) {
		return
	}
	p, err := egress.Preview(req.Context(), ws.DB(), body)
	if errors.Is(err, egress.ErrInvalid) {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	if errors.Is(err, evidence.ErrNotFound) {
		writeError(w, http.StatusNotFound, err)
		return
	}
	respond(w, http.StatusOK, p, err)
}

func giveConsent(w http.ResponseWriter, req *http.Request, ws *workspace.Workspace) {
	var body struct {
		By string `json:"by"`
	}
	if !decode(w, req, &body) {
		return
	}
	c, err := egress.Give(req.Context(), ws.DB(), body.By, time.Now())
	if errors.Is(err, egress.ErrNoProvider) || errors.Is(err, llm.ErrGatewayRefused) {
		writeError(w, http.StatusConflict, err)
		return
	}
	respond(w, http.StatusCreated, c, err)
}

// testLLM sends "say ok" to L8 so the user can check the provider and the log.
func testLLM(w http.ResponseWriter, req *http.Request, ws *workspace.Workspace) {
	store, err := llmSecrets(ws.DB())
	if err != nil {
		respond(w, 0, nil, err)
		return
	}
	c := egress.New(ws.DB(), store)
	res, err := c.Complete(req.Context(), egress.Request{Request: llm.Request{Point: llm.L8, System: "You are terse.", User: "say ok", Timeout: 120 * time.Second}})
	if err != nil {
		// The connection test is where a person checks the provider: it keeps the raw text.
		code, status := llmErrorCode(err)
		msg := err.Error()
		if code == CodeLLMDisabled {
			msg = llmErrorMessage(code, err)
		}
		writeLLMErrorBody(w, req, code, status, msg)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"text": res.Text, "callId": res.Call.ID, "model": res.Call.Model,
		"inputTokens": res.Call.InputTokens, "outputTokens": res.Call.OutputTokens, "costUsd": res.Call.CostUSD})
}

// writeLLMError maps egress/llm errors onto status codes (DESIGN §9.5).
func writeLLMError(w http.ResponseWriter, req *http.Request, err error) {
	code, status := llmErrorCode(err)
	writeLLMErrorBody(w, req, code, status, llmErrorMessage(code, err))
}

func writeLLMErrorBody(w http.ResponseWriter, req *http.Request, code string, status int, msg string) {
	var extra map[string]any
	if code == "CONSENT_REQUIRED" {
		extra = map[string]any{"preview": "/v1/workspaces/" + chi.URLParam(req, "ws") + "/egress/preview"}
	}
	writeErrorBody(w, status, code, msg, extra)
}

// llmErrorMessage is the message of an LLM failure a person meets on a
// screen: English words for AI off (the screen words the code), and for a
// failed call (busy, unavailable, budget, any other) a line in the server
// language — the raw text (provider words, HTTP codes) is only logged
// (llmErrorCode). The library's own text is not shown as it is.
func llmErrorMessage(code string, err error) string {
	switch code {
	case CodeLLMDisabled:
		return "AI is off: choose a provider in Settings > AI first"
	case CodeGenBusy, CodeGenLimit, CodeGenUnavailable, CodeGenFailed, CodeBudget:
		return llm.FailMessage(err)
	}
	return err.Error()
}

// Codes of a failed model call.
const (
	CodeGenBusy        = "GEN_BUSY"  // the provider stayed busy (429) after the retries
	CodeGenLimit       = "GEN_LIMIT" // the provider account hit its usage limit (not retried)
	CodeGenUnavailable = "GEN_UNAVAILABLE"
	CodeGenFailed      = "GEN_FAILED"
	CodeBudget         = "BUDGET_EXCEEDED"
)

// llmErrorCode names an LLM failure and its status (DESIGN §9.5). Shared by
// JSON responses (writeLLMError) and the ask stream's error event. A failed
// call is logged here with its raw text.
func llmErrorCode(err error) (string, int) {
	switch {
	case errors.Is(err, egress.ErrConsentRequired):
		return "CONSENT_REQUIRED", http.StatusConflict
	case errors.Is(err, llm.ErrDisabled):
		return CodeLLMDisabled, http.StatusConflict
	case errors.Is(err, llm.ErrBudget):
		return CodeBudget, http.StatusTooManyRequests
	case errors.Is(err, redact.ErrDenied), errors.Is(err, redact.ErrTooLarge):
		return "EGRESS_REFUSED", http.StatusUnprocessableEntity
	}
	log.Printf("api: llm call: %v", err)
	switch {
	case errors.Is(err, llm.ErrLimit):
		return CodeGenLimit, http.StatusServiceUnavailable
	case errors.Is(err, llm.ErrBusy):
		return CodeGenBusy, http.StatusServiceUnavailable
	case errors.Is(err, llm.ErrUnavailable):
		return CodeGenUnavailable, http.StatusServiceUnavailable
	}
	return CodeGenFailed, http.StatusBadGateway
}

func listEgress(w http.ResponseWriter, req *http.Request, ws *workspace.Workspace) {
	q := req.URL.Query()
	from, errFrom := parseDay(q.Get("from"))
	to, errTo := parseDay(q.Get("to"))
	if errFrom != nil || errTo != nil {
		writeError(w, http.StatusBadRequest, errors.New("from and to must be YYYY-MM-DD"))
		return
	}
	rows, err := egress.List(req.Context(), ws.DB(), from, to, 0)
	if err != nil || q.Get("format") != "csv" {
		respond(w, http.StatusOK, map[string]any{"rows": rows}, err)
		return
	}
	w.Header().Set("Content-Type", "text/csv; charset=utf-8")
	w.Header().Set("Content-Disposition", `attachment; filename="atlas-egress.csv"`)
	if err := egress.WriteCSV(w, rows); err != nil {
		log.Printf("api: egress csv: %v", err)
	}
}

func parseDay(s string) (time.Time, error) {
	if s == "" {
		return time.Time{}, nil
	}
	return time.ParseInLocation("2006-01-02", s, time.Local)
}
