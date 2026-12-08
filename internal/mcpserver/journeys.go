package mcpserver

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/forgen-team/atlas/internal/flow"
	"github.com/forgen-team/atlas/internal/narrate"
)

type journeysInput struct {
	Query string `json:"query,omitempty" jsonschema:"What to find in business names, step sentences and code names (e.g. payment, booking reception; Korean works too)"`
	ID    string `json:"id,omitempty" jsonschema:"One journey id, to see its step descriptions and code flow"`
	Area  string `json:"area,omitempty" jsonschema:"Narrow down by business area name"`
	common
}

type journeyRow struct {
	ID       string `json:"id"`
	Name     string `json:"name"`
	Area     string `json:"area,omitempty"`
	Screen   string `json:"screen"`
	Function string `json:"function"`
	Steps    *int   `json:"steps"` // null = not narrated yet
	Match    string `json:"match,omitempty"`
}

type journeyStep struct {
	N        int      `json:"n"`
	Text     string   `json:"text"`
	Unknown  bool     `json:"unknown,omitempty"`
	Cards    []string `json:"cards,omitempty"`
	Branches []string `json:"branches,omitempty"`
}

type traceStep struct {
	Level int    `json:"level"`
	Kind  string `json:"kind"`
	Label string `json:"label"`
	Where string `json:"where,omitempty"`
}

type journeysOutput struct {
	header
	Journeys *list[journeyRow] `json:"journeys,omitempty"`
	Journey  *journeyRow       `json:"journey,omitempty"`
	Stale    bool              `json:"stale,omitempty"`
	Steps    []journeyStep     `json:"steps,omitempty"`
	Trace    *list[traceStep]  `json:"trace,omitempty"`
}

func (s *Server) addJourneys() {
	t := readOnlyTool("journeys", "User journeys",
		"Finds user journeys that start at a screen (screen → API → service → DB table) by business name, step sentence or code name. With an id it returns the step descriptions (when they exist) and the code flow. It does not write new descriptions (do that in the atlas app).")
	mcp.AddTool(s.mcp, t, func(ctx context.Context, _ *mcp.CallToolRequest, in journeysInput) (*mcp.CallToolResult, any, error) {
		res, err := s.journeys(ctx, in)
		if err != nil {
			return failure(err), nil, nil
		}
		return res, nil, nil
	})
}

func (s *Server) journeys(ctx context.Context, in journeysInput) (*mcp.CallToolResult, error) {
	h, err := s.reg.get(ctx, in.Workspace)
	if err != nil {
		return nil, err
	}
	if id := strings.TrimSpace(in.ID); id != "" {
		return s.journey(ctx, h, id, in.Limit)
	}
	var rows []journeyRow
	if q := strings.TrimSpace(in.Query); q != "" {
		hits, err := narrate.SearchJourneys(ctx, h.db, q)
		if err != nil {
			return nil, err
		}
		for _, x := range hits {
			r := journeyRowOf(x.Journey)
			r.Match = x.Match.Kind + ": " + clip(x.Match.Text, 120)
			rows = append(rows, r)
		}
	} else {
		list, err := narrate.ListJourneys(ctx, h.db, flow.JourneyFilter{})
		if err != nil {
			return nil, err
		}
		for _, j := range list {
			rows = append(rows, journeyRowOf(j))
		}
	}
	if area := strings.TrimSpace(in.Area); area != "" {
		kept := rows[:0]
		for _, r := range rows {
			if strings.Contains(r.Area, area) {
				kept = append(kept, r)
			}
		}
		rows = kept
	}
	return fit(clampLimit(in.Limit), func(n int) (rendered, error) {
		l := topN(rows, n)
		narrated := 0
		for _, r := range rows {
			if r.Steps != nil {
				narrated++
			}
		}
		sum := fmt.Sprintf("%d user journeys (%d described) — top %d. Use the id for details", l.Total, narrated, len(l.Items))
		return rendered{summary: sum, body: journeysOutput{header: h.header(ctx), Journeys: &l}}, nil
	})
}

func journeyRowOf(j narrate.JourneySummary) journeyRow {
	r := journeyRow{ID: j.ID, Name: j.Name, Screen: j.Screen.File, Function: j.Function, Steps: j.StepCount}
	if j.Area != nil {
		r.Area = j.Area.Name
	}
	if j.Screen.Route != nil {
		r.Screen += " (" + *j.Screen.Route + ")"
	}
	return r
}

func (s *Server) journey(ctx context.Context, h *wsHandle, id string, limit int) (*mcp.CallToolResult, error) {
	d, err := narrate.GetJourney(ctx, h.db, id)
	if errors.Is(err, flow.ErrNotFound) {
		return nil, fmt.Errorf("no journey %s; find it with query and use its id", id)
	}
	if err != nil {
		return nil, err
	}
	row := journeyRowOf(d.Journey)
	var steps []journeyStep
	stale := false
	if nar := d.Narration; nar != nil {
		stale = nar.Stale
		for i, st := range nar.Steps {
			js := journeyStep{N: i + 1, Text: st.Text, Unknown: st.Unknown}
			for _, c := range st.Cards {
				js.Cards = append(js.Cards, fmt.Sprintf("%s %s (%s)", c.ID, c.Title, gradeNames[c.Grade]))
			}
			for _, b := range st.Branches {
				js.Branches = append(js.Branches, fmt.Sprintf("%s → %s [%s]", b.When, b.Then, b.Location))
			}
			steps = append(steps, js)
		}
	}
	trace := make([]traceStep, 0, len(d.Trace.Steps))
	for _, st := range d.Trace.Steps {
		if st.Repeat {
			continue
		}
		trace = append(trace, traceStep{Level: st.Level, Kind: st.Kind, Label: st.Label, Where: where(st.Source, st.Sub, 0)})
	}
	var notes []string
	if d.Narration == nil {
		notes = append(notes, "This journey has no step description yet (it can be made in the atlas app); only the code flow is returned")
	} else if stale {
		notes = append(notes, "The code has changed, so the step description may be out of date")
	}
	return fit(max(clampLimit(limit), 30), func(n int) (rendered, error) {
		tl := topN(trace, n)
		out := journeysOutput{header: h.header(ctx, notes...), Journey: &row, Stale: stale, Steps: steps, Trace: &tl}
		sum := fmt.Sprintf("Journey '%s' — %d step descriptions · %d code-flow steps (top %d)", row.Name, len(steps), tl.Total, len(tl.Items))
		return rendered{summary: sum, body: out}, nil
	})
}
