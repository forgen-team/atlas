package graph

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/forgen-team/atlas/internal/cards"
	"github.com/forgen-team/atlas/internal/evidence"
	"github.com/forgen-team/atlas/internal/id"
	"github.com/forgen-team/atlas/internal/outlang"
)

// Claims per system card (each with one code_span evidence).
const (
	MaxRouteClaims  = 5
	MaxTableClaims  = 5
	MaxExportClaims = 3
	MaxHTTPClaims   = 3
)

// SystemBody is the body of a system card (design §4.3 system).
type SystemBody struct {
	Component SystemComponent `json:"component"`
}

// SystemComponent is the component part of a system card body.
type SystemComponent struct {
	ID          string   `json:"id"`
	Repo        string   `json:"repo"`
	Name        string   `json:"name"`
	Rule        string   `json:"rule"`
	Paths       []string `json:"paths"`
	Entrypoints []string `json:"entrypoints"`
	Routes      []string `json:"routes"`
	Tables      []string `json:"tables"`
	DependsOn   []string `json:"dependsOn"`
	DependedBy  []string `json:"dependedBy"`
}

// claimSpec is a deterministic claim and the code lines it rests on.
type claimSpec struct {
	text        string
	path        string
	start, end  int
	symbolPath  string
	snapshotID  string
	workspaceID string
}

// CardStats reports the system card sync.
type CardStats struct {
	Created  int `json:"created"`
	Updated  int `json:"updated"`
	Kept     int `json:"kept"`
	Archived int `json:"archived"`
	Claims   int `json:"claimsAdded"`
	Removed  int `json:"claimsRemoved"`
}

type existingCard struct {
	id, title, area, body string
	archived              bool
}

// syncSystemCards keeps one extracted system card per component: new
// components get a card, existing ones are updated (claims with the same
// sentence keep their review state) and cards of vanished components are
// archived.
func syncSystemCards(ctx context.Context, db *sql.DB, workspaceID string, comps []*Component, l outlang.Lang) (CardStats, error) {
	var st CardStats
	existing, err := loadSystemCards(ctx, db, workspaceID)
	if err != nil {
		return st, err
	}
	files := map[[2]string][]string{}
	for _, c := range comps {
		specs, err := claimSpecs(ctx, db, workspaceID, c, files, l)
		if err != nil {
			return st, err
		}
		if err := syncCard(ctx, db, workspaceID, c, existing[c.ID], specs, &st); err != nil {
			return st, fmt.Errorf("system card %s: %w", c.Name, err)
		}
		delete(existing, c.ID)
	}
	now := id.Now()
	for _, cid := range sortedKeys(existing) {
		if e := existing[cid]; !e.archived {
			if _, err := db.ExecContext(ctx, `UPDATE cards SET archived_at = ? WHERE id = ?`, now, e.id); err != nil {
				return st, fmt.Errorf("archive card: %w", err)
			}
			st.Archived++
		}
	}
	return st, nil
}

func loadSystemCards(ctx context.Context, db *sql.DB, workspaceID string) (map[string]existingCard, error) {
	rows, err := db.QueryContext(ctx, `SELECT id, COALESCE(json_extract(body_json, '$.component.id'), ''), title, COALESCE(area_id, ''), body_json,
		archived_at IS NOT NULL FROM cards WHERE workspace_id = ? AND kind = 'system' AND origin = 'extracted' ORDER BY created_at, id`, workspaceID)
	if err != nil {
		return nil, fmt.Errorf("system cards: %w", err)
	}
	defer rows.Close()
	out := map[string]existingCard{}
	for rows.Next() {
		var e existingCard
		var comp string
		if err := rows.Scan(&e.id, &comp, &e.title, &e.area, &e.body, &e.archived); err != nil {
			return nil, err
		}
		if _, dup := out[comp]; comp != "" && !dup {
			out[comp] = e
		}
	}
	return out, rows.Err()
}

func systemBody(c *Component) (json.RawMessage, error) {
	sc := SystemComponent{ID: c.ID, Repo: c.Source, Name: c.Name, Rule: c.Rule, Paths: c.Paths,
		Entrypoints: []string{}, Routes: []string{}, Tables: []string{}, DependsOn: []string{}, DependedBy: []string{}}
	for _, e := range c.Detail.Entrypoints {
		sc.Entrypoints = append(sc.Entrypoints, e.Name)
	}
	for _, r := range c.Detail.Routes {
		sc.Routes = append(sc.Routes, strings.TrimSpace(r.Method+" "+r.Path))
	}
	for _, t := range c.Detail.Tables {
		sc.Tables = append(sc.Tables, t.Name)
	}
	for _, d := range c.Detail.DependsOn {
		sc.DependsOn = append(sc.DependsOn, d.ID)
	}
	for _, d := range c.Detail.DependedBy {
		sc.DependedBy = append(sc.DependedBy, d.ID)
	}
	return json.Marshal(SystemBody{Component: sc})
}

func syncCard(ctx context.Context, db *sql.DB, workspaceID string, c *Component, e existingCard, specs []claimSpec, st *CardStats) error {
	body, err := systemBody(c)
	if err != nil {
		return err
	}
	title := c.Source + "/" + c.Name
	if e.id == "" {
		claims, err := saveEvidence(ctx, db, specs, st)
		if err != nil {
			return err
		}
		_, err = cards.Create(ctx, db, cards.NewCard{WorkspaceID: workspaceID, Kind: "system", Title: title, AreaID: c.AreaID,
			Body: body, Origin: "extracted", Claims: claims})
		st.Created++
		st.Claims += len(claims)
		return err
	}
	if e.archived {
		if _, err := db.ExecContext(ctx, `UPDATE cards SET archived_at = NULL WHERE id = ?`, e.id); err != nil {
			return err
		}
	}
	if body, err = keepOtherKeys(e.body, body); err != nil {
		return err
	}
	changed := e.title != title || e.area != c.AreaID || !jsonEqual(e.body, body)
	if changed {
		area := c.AreaID
		if _, err := cards.Update(ctx, db, e.id, cards.Patch{Title: &title, AreaID: &area, Body: body}); err != nil {
			return err
		}
	}
	claimsChanged, err := syncClaims(ctx, db, e.id, specs, st)
	if changed || claimsChanged {
		st.Updated++
	} else {
		st.Kept++
	}
	return err
}

// keepOtherKeys puts the fresh "component" into the stored body and keeps
// every other key (body.narrated from L4 narration, anything people add).
func keepOtherKeys(stored string, fresh []byte) ([]byte, error) {
	merged := map[string]json.RawMessage{}
	if err := json.Unmarshal([]byte(stored), &merged); err != nil {
		return nil, fmt.Errorf("stored system card body: %w", err)
	}
	var f map[string]json.RawMessage
	if err := json.Unmarshal(fresh, &f); err != nil {
		return nil, err
	}
	for k, v := range f {
		merged[k] = v
	}
	return json.Marshal(merged)
}

func jsonEqual(a string, b []byte) bool {
	var x, y bytes.Buffer
	if json.Compact(&x, []byte(a)) != nil || json.Compact(&y, b) != nil {
		return false
	}
	return bytes.Equal(x.Bytes(), y.Bytes())
}

// syncClaims removes claims whose sentence is no longer produced and adds the new ones.
func syncClaims(ctx context.Context, db *sql.DB, cardID string, specs []claimSpec, st *CardStats) (bool, error) {
	card, err := cards.Get(ctx, db, cardID)
	if err != nil {
		return false, err
	}
	want := map[string]bool{}
	for _, s := range specs {
		want[s.text] = true
	}
	foreign, err := narratedClaims(ctx, db, cardID)
	if err != nil {
		return false, err
	}
	have := map[string]bool{}
	changed := false
	for _, cl := range card.Claims {
		if foreign[cl.ID] || !graphSentence(cl.Text) {
			have[cl.Text] = have[cl.Text] || want[cl.Text] // not ours (narrated or added by people): keep, never duplicate
			continue
		}
		if want[cl.Text] && !have[cl.Text] {
			have[cl.Text] = true
			continue
		}
		if err := cards.DeleteClaim(ctx, db, cl.ID); err != nil {
			return changed, err
		}
		st.Removed++
		changed = true
	}
	var todo []claimSpec
	for _, s := range specs {
		if !have[s.text] {
			todo = append(todo, s)
		}
	}
	claims, err := saveEvidence(ctx, db, todo, st)
	if err != nil {
		return changed, err
	}
	for _, cl := range claims {
		if _, _, err := cards.AddClaim(ctx, db, cardID, cl); err != nil {
			return true, err
		}
		st.Claims++
		changed = true
	}
	return changed, nil
}

// graphSentence reports whether text is one of the graph's claim sentences
// (either language: a workspace whose language changed replaces the old ones).
func graphSentence(text string) bool {
	return cards.FactSentence(text)
}

// narratedClaims are the card's claims a narration (internal/narrate) made.
func narratedClaims(ctx context.Context, db *sql.DB, cardID string) (map[string]bool, error) {
	rows, err := db.QueryContext(ctx, `SELECT j.value FROM narrate_outputs o, json_each(o.claim_ids_json) j WHERE o.card_id = ?`, cardID)
	if err != nil {
		return nil, fmt.Errorf("narrated claims: %w", err)
	}
	defer rows.Close()
	out := map[string]bool{}
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		out[id] = true
	}
	return out, rows.Err()
}

// saveEvidence stores the code_span evidence of each claim.
func saveEvidence(ctx context.Context, db *sql.DB, specs []claimSpec, st *CardStats) ([]cards.NewClaim, error) {
	out := []cards.NewClaim{}
	for _, s := range specs {
		ev, err := evidence.CodeSpan(ctx, db, s.workspaceID, s.snapshotID, s.path, s.start, s.end, s.symbolPath)
		if errors.Is(err, evidence.ErrNotFound) && s.symbolPath != "" {
			ev, err = evidence.CodeSpan(ctx, db, s.workspaceID, s.snapshotID, s.path, s.start, s.end, "")
		}
		if err != nil {
			return nil, err
		}
		if err := evidence.Save(ctx, db, &ev); err != nil {
			return nil, err
		}
		out = append(out, cards.NewClaim{Text: s.text, EvidenceIDs: []string{ev.ID}})
	}
	return out, nil
}
