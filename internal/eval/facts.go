package eval

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"sort"
	"strings"

	"github.com/forgen-team/atlas/internal/ask"
	"github.com/forgen-team/atlas/internal/evidence"
	"github.com/forgen-team/atlas/internal/impact"
	"github.com/forgen-team/atlas/internal/verify"
)

// Facts are what a run measured automatically for one item, stored with the
// result (eval_results.facts_json) so the metrics never change afterwards.
type Facts struct {
	Mode   string `json:"mode"` // ask answer mode: llm | pack_only | error ("" = no turn)
	Reason string `json:"reason,omitempty"`
	// PackItems is the size of the evidence pack.
	PackItems int `json:"packItems"`
	// Citations shown to the user (claim citations, or pack items without a
	// model) and how many pass the machine check again (§6.4 location +
	// literal); Failed names the refs that did not.
	Citations       int         `json:"citations"`
	CitationsPassed int         `json:"citationsPassed"`
	Failed          []string    `json:"failed"`
	Claims          []ClaimFact `json:"claims"`
	// AutoUnknown: the answer said "모름" (no claim), a default for the judgment.
	AutoUnknown bool `json:"autoUnknown"`
	// Set / Set2 are the evidence sets of the first and the repeated ask (keys, sorted).
	Set      []string `json:"set"`
	Set2     []string `json:"set2,omitempty"`
	Repeated bool     `json:"repeated"`
	// Breaks: each place the user said breaks, found in the impact result or not.
	Breaks      []BreakFact `json:"breaks"`
	ImpactNodes int         `json:"impactNodes"`
	ImpactError string      `json:"impactError,omitempty"`
}

// ClaimFact is one verified sentence: its grade and cited refs.
type ClaimFact struct {
	Grade string   `json:"grade"`
	Refs  []string `json:"refs"`
}

// BreakFact is one expected broken place and the impact node that matched it.
type BreakFact struct {
	Expect string `json:"expect"`
	Found  bool   `json:"found"`
	Match  string `json:"match,omitempty"`
}

// turnFacts measures one answered turn.
func turnFacts(ctx context.Context, db *sql.DB, t ask.Turn) (Facts, error) {
	f := Facts{Mode: ask.ModeError, PackItems: len(t.Pack.Items), Failed: []string{}, Claims: []ClaimFact{}, Breaks: []BreakFact{}}
	if t.Answer != nil {
		f.Mode, f.Reason = t.Answer.Mode, t.Answer.Reason
	}
	if f.Mode != ask.ModeLLM {
		return f, packFacts(ctx, db, t.Pack, &f)
	}
	keys := map[string]bool{}
	for _, c := range t.Answer.Claims {
		cf := ClaimFact{Grade: c.Grade, Refs: []string{}}
		var items []ask.Item
		for _, ce := range c.Evidence {
			cf.Refs = append(cf.Refs, ce.Ref)
			if it, ok := t.Pack.Find(ce.Ref); ok {
				items = append(items, it)
				keys[evKey(it.Evidence)] = true
			} else {
				f.Citations++
				f.Failed = append(f.Failed, ce.Ref)
			}
		}
		passed, err := checkClaim(ctx, db, c.Text, items)
		if err != nil {
			return f, err
		}
		for i, ok := range passed {
			f.Citations++
			if ok {
				f.CitationsPassed++
			} else {
				f.Failed = append(f.Failed, items[i].Ref)
			}
		}
		f.Claims = append(f.Claims, cf)
	}
	f.Set = sortedKeys(keys)
	f.AutoUnknown = len(t.Answer.Claims) == 0
	return f, nil
}

// packFacts: without a model the pack itself is what is shown, so every
// item is a citation (location check only — there is no sentence).
func packFacts(ctx context.Context, db *sql.DB, p ask.Pack, f *Facts) error {
	keys := map[string]bool{}
	for _, it := range p.Items {
		ok, err := locate(ctx, db, it.Evidence)
		if err != nil {
			return err
		}
		f.Citations++
		if ok {
			f.CitationsPassed++
		} else {
			f.Failed = append(f.Failed, it.Ref)
		}
		keys[evKey(it.Evidence)] = true
	}
	f.Set = sortedKeys(keys)
	f.AutoUnknown = len(p.Items) == 0
	return nil
}

// checkClaim re-runs the machine check of one sentence's citations: each
// place still exists with the same text, each quote holds a literal of the
// sentence, and every literal is in some cited quote.
func checkClaim(ctx context.Context, db *sql.DB, text string, items []ask.Item) ([]bool, error) {
	lits := evidence.ExtractLiterals(text)
	found := make([]bool, len(lits))
	checks := make([]evidence.Verification, len(items))
	for i, it := range items {
		ev, err := verify.Excerpt(ctx, db, it.Evidence)
		if err != nil {
			return nil, err
		}
		checks[i] = verify.Literals(text, ev)
		for j, l := range checks[i].Literals {
			found[j] = found[j] || l.Found
		}
	}
	all := true
	for _, ok := range found {
		all = all && ok
	}
	out := make([]bool, len(items))
	for i, it := range items {
		live, err := locate(ctx, db, it.Evidence)
		if err != nil {
			return nil, err
		}
		out[i] = live && all && (len(lits) == 0 || len(checks[i].Matched) > 0)
	}
	return out, nil
}

// locate re-reads the place (same rule as the ask verifier, §6.4 step 2).
func locate(ctx context.Context, db *sql.DB, ev evidence.Evidence) (bool, error) {
	if ev.ID != "" {
		saved, err := evidence.Get(ctx, db, ev.ID)
		if errors.Is(err, evidence.ErrNotFound) {
			return false, nil
		}
		return err == nil && saved.State != evidence.StateOrphaned, err
	}
	l := ev.Locator
	if ev.Kind == evidence.KindCodeSpan {
		content, err := evidence.FileContent(ctx, db, l.SnapshotID, l.Path)
		if errors.Is(err, evidence.ErrNotFound) {
			return false, nil
		}
		if err != nil {
			return false, err
		}
		lines, ok := evidence.Lines(content, l.StartLine, l.EndLine)
		return ok && lines == ev.Quote, nil
	}
	it, err := evidence.GetItem(ctx, db, l.ItemID)
	if errors.Is(err, evidence.ErrNotFound) {
		return false, nil
	}
	return err == nil && evidence.QuoteIn(it.Title+"\n"+it.Body, ev.Quote), err
}

// evKey names the place an evidence points at, independent of its pack ref,
// so two asks can be compared as sets (reproducibility).
func evKey(ev evidence.Evidence) string {
	switch {
	case ev.ID != "":
		return "ev:" + ev.ID
	case ev.Kind == evidence.KindCodeSpan:
		return fmt.Sprintf("code:%s:%s:%d-%d", ev.Locator.SnapshotID, ev.Locator.Path, ev.Locator.StartLine, ev.Locator.EndLine)
	}
	sum := sha256.Sum256([]byte(ev.Quote))
	return "item:" + ev.Locator.ItemID + ":" + hex.EncodeToString(sum[:])[:12]
}

func sortedKeys(m map[string]bool) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

// SameSet reports whether two evidence sets hold the same keys (order ignored).
func SameSet(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	x, y := append([]string{}, a...), append([]string{}, b...)
	sort.Strings(x)
	sort.Strings(y)
	for i := range x {
		if x[i] != y[i] {
			return false
		}
	}
	return true
}

// breakFacts matches each expected broken place against the impact result
// (reached nodes, co-changed files, test files). A place matches a node when
// it equals, or is a path/name suffix of, "[소스:]경로" or "경로#이름".
func breakFacts(breaks []string, g *impact.Graph) []BreakFact {
	out := make([]BreakFact, len(breaks))
	var cands []string
	if g != nil {
		for _, n := range append(append([]impact.Node{}, g.Nodes...), g.Tests.Files...) {
			cands = append(cands, n.Path, n.Source+":"+n.Path, n.Symbol, n.Source+":"+n.Symbol)
		}
		for _, c := range g.Coupled {
			cands = append(cands, c.Path, c.Source+":"+c.Path)
		}
	}
	for i, b := range breaks {
		out[i] = BreakFact{Expect: b}
		if m := matchPlace(b, cands); m != "" {
			out[i].Found, out[i].Match = true, m
		}
	}
	return out
}

func matchPlace(expect string, cands []string) string {
	e := strings.TrimSpace(expect)
	if e == "" {
		return ""
	}
	for _, c := range cands {
		if c == "" || strings.HasSuffix(c, ":") {
			continue
		}
		if c == e || strings.HasSuffix(c, "/"+e) || strings.HasSuffix(c, ":"+e) || strings.HasSuffix(c, "#"+e) {
			return c
		}
	}
	return ""
}
