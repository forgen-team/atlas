package mcpserver

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/forgen-team/atlas/internal/cards"
	"github.com/forgen-team/atlas/internal/egress"
)

// claimsShown bounds the claims of one card in a list.
const claimsShown = 3

type rulesInput struct {
	Query  string `json:"query,omitempty" jsonschema:"What to find in rule titles and sentences (e.g. discount, booking cancellation; Korean works too). Empty: newest first"`
	ID     string `json:"id,omitempty" jsonschema:"One card id, to see it in detail with its evidence"`
	Area   string `json:"area,omitempty" jsonschema:"Narrow down by business area name"`
	Status string `json:"status,omitempty" jsonschema:"Review status (confirmed, unreviewed, rejected …). Empty: all except rejected"`
	common
}

type ruleClaim struct {
	Text     string   `json:"text"`
	Grade    string   `json:"grade"`
	Status   string   `json:"status"`
	Conflict bool     `json:"conflict,omitempty"`
	Evidence []ruleEv `json:"evidence,omitempty"`
}

type ruleEv struct {
	Kind  string `json:"kind"`
	Where string `json:"where"`
	Quote string `json:"quote,omitempty"`
	State string `json:"state,omitempty"` // fresh | needs_recheck | …
	// LiteralOK: every number and name of the claim is in the quote.
	LiteralOK bool `json:"literalOK"`
}

type ruleCard struct {
	ID         string      `json:"id"`
	Title      string      `json:"title"`
	Grade      string      `json:"grade"`
	GradeLabel string      `json:"gradeLabel"`
	Status     string      `json:"status"`
	Conflict   bool        `json:"conflict,omitempty"`
	Area       string      `json:"area,omitempty"`
	Claims     []ruleClaim `json:"claims"`
	MoreClaims int         `json:"moreClaims,omitempty"`
}

type rulesOutput struct {
	header
	Grades map[string]string `json:"grades"`
	Cards  list[ruleCard]    `json:"cards"`
}

func (s *Server) addBusinessRules() {
	t := readOnlyTool("business_rules", "Business rules",
		"Finds policy cards (business rules). Each card comes with its evidence grade (code=confirmed by code, doc=matches documents, inferred=inferred, unknown=no evidence), review status, claim sentences and evidence locations. With an id it returns all claims and evidence quotes of that card.")
	mcp.AddTool(s.mcp, t, func(ctx context.Context, _ *mcp.CallToolRequest, in rulesInput) (*mcp.CallToolResult, any, error) {
		res, err := s.rules(ctx, in)
		if err != nil {
			return failure(err), nil, nil
		}
		return res, nil, nil
	})
}

func (s *Server) rules(ctx context.Context, in rulesInput) (*mcp.CallToolResult, error) {
	h, err := s.reg.get(ctx, in.Workspace)
	if err != nil {
		return nil, err
	}
	areas, err := areaNames(ctx, h)
	if err != nil {
		return nil, err
	}
	if id := strings.TrimSpace(in.ID); id != "" {
		c, err := cards.Get(ctx, h.db, id)
		if errors.Is(err, cards.ErrNotFound) {
			return nil, fmt.Errorf("no card %s", id)
		}
		if err != nil {
			return nil, err
		}
		return fit(maxLimit, func(n int) (rendered, error) {
			rc := toRuleCard(c, areas, n, true)
			out := rulesOutput{header: h.header(ctx), Grades: gradeNames, Cards: topN([]ruleCard{rc}, 1)}
			return rendered{summary: fmt.Sprintf("Card %s '%s' — %s · %s · %d claims", c.ID, c.Title, gradeNames[c.Grade], c.Status, len(c.Claims)), body: out}, nil
		})
	}
	all, err := cards.List(ctx, h.db, cards.Filter{Kind: "policy", Status: in.Status, Q: in.Query, Limit: 1000, ByScore: true})
	if err != nil {
		return nil, err
	}
	area := strings.TrimSpace(in.Area)
	var kept []cards.Card
	for _, c := range all {
		if in.Status == "" && c.Status == "rejected" {
			continue
		}
		if area != "" && !strings.Contains(areas[c.AreaID], area) {
			continue
		}
		kept = append(kept, c)
	}
	return fit(clampLimit(in.Limit), func(n int) (rendered, error) {
		shown := make([]ruleCard, 0, min(n, len(kept)))
		for _, c := range kept[:min(n, len(kept))] {
			full, err := cards.Get(ctx, h.db, c.ID)
			if err != nil {
				return rendered{}, err
			}
			shown = append(shown, toRuleCard(full, areas, claimsShown, false))
		}
		out := rulesOutput{header: h.header(ctx), Grades: gradeNames, Cards: list[ruleCard]{Total: len(kept), Items: shown}}
		byGrade := map[string]int{}
		for _, c := range kept {
			byGrade[c.Grade]++
		}
		sum := fmt.Sprintf("%d policy cards (confirmed by code %d · documents %d · inferred %d · no evidence %d) — top %d", len(kept),
			byGrade["code"], byGrade["doc"], byGrade["inferred"], byGrade["unknown"], len(shown))
		return rendered{summary: sum, body: out}, nil
	})
}

func areaNames(ctx context.Context, h *wsHandle) (map[string]string, error) {
	rows, err := h.db.QueryContext(ctx, `SELECT id, name FROM areas`)
	if err != nil {
		return nil, fmt.Errorf("areas: %w", err)
	}
	defer rows.Close()
	out := map[string]string{}
	for rows.Next() {
		var id, name string
		if err := rows.Scan(&id, &name); err != nil {
			return nil, err
		}
		out[id] = name
	}
	return out, rows.Err()
}

// toRuleCard shapes a card with up to n claims; detail adds every evidence and its quote.
func toRuleCard(c cards.Card, areas map[string]string, n int, detail bool) ruleCard {
	rc := ruleCard{ID: c.ID, Title: c.Title, Grade: c.Grade, GradeLabel: gradeNames[c.Grade], Status: c.Status, Conflict: c.Conflict,
		Area: areas[c.AreaID], Claims: []ruleClaim{}}
	for i, cl := range c.Claims {
		if i == n {
			rc.MoreClaims = len(c.Claims) - n
			break
		}
		x := ruleClaim{Text: cl.Text, Grade: cl.Grade, Status: cl.Status, Conflict: cl.Conflict}
		for j, ev := range cl.Evidence {
			if !detail && j == 1 {
				break
			}
			e := ruleEv{Kind: ev.Evidence.Kind, Where: egress.Label(ev.Evidence), State: ev.Evidence.State, LiteralOK: ev.Verify.OK}
			if detail {
				e.Quote = clip(ev.Evidence.Quote, quoteRunes)
			}
			x.Evidence = append(x.Evidence, e)
		}
		rc.Claims = append(rc.Claims, x)
	}
	return rc
}
