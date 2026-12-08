package mcpserver

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/forgen-team/atlas/internal/ask"
	"github.com/forgen-team/atlas/internal/egress"
	"github.com/forgen-team/atlas/internal/llm"
	"github.com/forgen-team/atlas/internal/secrets"
)

type askInput struct {
	Question string `json:"question" jsonschema:"What you want to know, in any language. e.g. What happens to the payment when a booking is cancelled? (Korean works too)"`
	AI       *bool  `json:"ai,omitempty" jsonschema:"false: evidence pack only, no AI. Empty: follow the atlas settings (evidence pack only when outbound sending is off or consent is missing)"`
	common
}

type askClaim struct {
	// Role is where the sentence sits: answer, behavior, condition, note — or,
	// for "what does changing X reach" questions, change (must change with
	// it), check (may break) and safe (not affected).
	Role       string   `json:"role,omitempty"`
	Text       string   `json:"text"`
	Grade      string   `json:"grade"`
	GradeLabel string   `json:"gradeLabel"`
	Conflict   bool     `json:"conflict,omitempty"`
	Refs       []string `json:"refs"`
}

type askEvidence struct {
	Ref     string   `json:"ref"`
	From    string   `json:"from"` // card | symbol | code | item | flow | impact
	Where   string   `json:"where"`
	Card    string   `json:"card,omitempty"`
	Matched []string `json:"matched"`
	Quote   string   `json:"quote,omitempty"`
}

type askUnknown struct {
	Question string `json:"question"`
	Why      string `json:"why"`
}

type askOutput struct {
	header
	Question string            `json:"question"`
	Mode     string            `json:"mode"` // llm | pack_only | error
	AIOff    string            `json:"aiOff,omitempty"`
	Terms    []string          `json:"terms"`
	Claims   []askClaim        `json:"claims"`
	Unknowns []askUnknown      `json:"unknowns"`
	Unseen   []string          `json:"unseen,omitempty"`
	Removed  int               `json:"removedByCheck,omitempty"`
	Evidence list[askEvidence] `json:"evidence"`
}

// aiOffReasons say why there is no AI answer.
var aiOffReasons = map[string]string{
	ask.ReasonNoLLM:    "asked with ai=false, so no AI was used",
	ask.ReasonDisabled: "AI (outbound sending) is off in the atlas settings",
	ask.ReasonConsent:  "outbound consent is missing (consent in the atlas app settings to get an AI answer)",
}

func (s *Server) addAsk() {
	t := readOnlyTool("ask", "Ask",
		"atlas's Ask. Builds an evidence pack (E1, E2 …) from cards, code and documents using the words of the question; when AI is on in atlas and consent is given, it also returns an answer that cites only that evidence (citations are checked locally against the text). Otherwise only the evidence pack is returned. Conversations are not saved.")
	t.Annotations.OpenWorldHint = nil // may reach the AI provider the owner configured
	mcp.AddTool(s.mcp, t, func(ctx context.Context, _ *mcp.CallToolRequest, in askInput) (*mcp.CallToolResult, any, error) {
		res, err := s.ask(ctx, in)
		if err != nil {
			return failure(err), nil, nil
		}
		return res, nil, nil
	})
}

func (s *Server) ask(ctx context.Context, in askInput) (*mcp.CallToolResult, error) {
	q := strings.TrimSpace(in.Question)
	if q == "" {
		return nil, errors.New("question is empty")
	}
	h, err := s.reg.get(ctx, in.Workspace)
	if err != nil {
		return nil, err
	}
	wantAI := in.AI == nil || *in.AI
	off := ""
	if wantAI {
		if off, err = aiOff(ctx, h); err != nil {
			return nil, err
		}
	}
	engine := ask.Engine{DB: h.db, WorkspaceID: h.info.ID}
	if wantAI && off == "" {
		rw, err := openWritable(h.path)
		if err != nil {
			return nil, err
		}
		defer rw.Close()
		engine.DB, engine.LLM = rw, s.llmClient(rw)
	}
	turn, askErr := engine.Ask(ctx, ask.Input{Question: q, NoLLM: !wantAI, NoSave: true}, func(ask.Event) {})
	if turn.Answer == nil {
		if askErr == nil {
			askErr = errors.New("ask returned no answer")
		}
		return nil, askErr
	}
	if off != "" {
		turn.Answer.Reason = off
	}
	var notes []string
	if askErr != nil {
		notes = append(notes, "Could not get an AI answer: "+clip(askErr.Error(), 200))
	}
	return fit(clampLimit(in.Limit), func(n int) (rendered, error) {
		out := askResult(h.header(ctx, notes...), turn, n)
		var sum string
		switch out.Mode {
		case ask.ModeLLM:
			sum = fmt.Sprintf("AI answer: %d verified claims · %d unknown · %d evidence items (%d claims dropped by verification)", len(out.Claims), len(out.Unknowns), out.Evidence.Total, out.Removed)
		default:
			sum = fmt.Sprintf("No AI answer (%s) — %d evidence items", out.AIOff, out.Evidence.Total)
		}
		return rendered{summary: sum, body: out}, nil
	})
}

// aiOff reads the workspace's egress settings and consent (the check ask
// makes before writing) and says why no AI call may be made, "" when one may.
func aiOff(ctx context.Context, h *wsHandle) (string, error) {
	st, err := egress.Load(ctx, h.db)
	if err != nil {
		return "", err
	}
	if !st.Enabled(llm.L6) {
		return ask.ReasonDisabled, nil
	}
	consent, err := egress.LoadConsent(ctx, h.db)
	if err != nil {
		return "", err
	}
	if !consent.Valid(st) {
		return ask.ReasonConsent, nil
	}
	return "", nil
}

func (s *Server) llmClient(db *sql.DB) *egress.Client {
	store := s.opts.Secrets
	if store == nil {
		store = secrets.New(s.opts.DataDir)
	}
	c := egress.New(db, store)
	if s.opts.LLMBase != nil {
		c.Base = *s.opts.LLMBase
	}
	return c
}

func askResult(h header, t ask.Turn, n int) askOutput {
	a := t.Answer
	out := askOutput{header: h, Question: t.Question, Mode: a.Mode, Terms: []string{}, Claims: []askClaim{}, Unknowns: []askUnknown{},
		Unseen: a.Unseen, Removed: a.RemovedClaims}
	if a.Mode != ask.ModeLLM {
		out.AIOff = aiOffReasons[a.Reason]
		if out.AIOff == "" {
			out.AIOff = a.Reason
		}
	}
	for _, c := range t.Pack.Concepts {
		out.Terms = append(out.Terms, c.Key)
	}
	for _, c := range a.Claims {
		refs := make([]string, len(c.Evidence))
		for i, e := range c.Evidence {
			refs[i] = e.Ref
		}
		out.Claims = append(out.Claims, askClaim{Role: c.Role, Text: c.Text, Grade: c.Grade, GradeLabel: gradeNames[c.Grade], Conflict: c.Conflict, Refs: refs})
	}
	for _, u := range a.Unknowns {
		out.Unknowns = append(out.Unknowns, askUnknown{Question: u.Question, Why: u.Why})
	}
	// Cited items first, so a short list still shows what the answer leans on.
	cited := map[string]bool{}
	for _, c := range out.Claims {
		for _, r := range c.Refs {
			cited[r] = true
		}
	}
	items := make([]askEvidence, 0, len(t.Pack.Items))
	var rest []askEvidence
	for _, it := range t.Pack.Items {
		e := askEvidence{Ref: it.Ref, From: it.Source, Where: it.Label, Card: it.CardTitle, Matched: it.Matched, Quote: clip(it.Evidence.Quote, quoteRunes)}
		if cited[it.Ref] {
			items = append(items, e)
		} else {
			rest = append(rest, e)
		}
	}
	out.Evidence = topN(append(items, rest...), n)
	return out
}
