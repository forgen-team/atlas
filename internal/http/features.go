package httpapi

import (
	"context"
	"errors"
	"net/http"
	"slices"

	"github.com/go-chi/chi/v5"

	"github.com/forgen-team/atlas/internal/cards"
	"github.com/forgen-team/atlas/internal/flow"
	"github.com/forgen-team/atlas/internal/id"
	"github.com/forgen-team/atlas/internal/narrate"
	"github.com/forgen-team/atlas/internal/review"
	"github.com/forgen-team/atlas/internal/terms"
	"github.com/forgen-team/atlas/internal/workspace"
)

// featureRoutes mounts the business features (재설계 시안 v2) under /v1/workspaces/{ws}:
//
//	GET  /features        → {features, namedAt} — every feature, most used first
//	GET  /features/{id}   → the feature, its chart, linked features and its rules as sentences
//	POST /features/{id}/rules/narrate → a narrate job (L2) over its rules that read only as code (202)
//	POST /features/names  → the model's business names (S only; the same input sends nothing)
//	POST /features/groups → the model's business groups (S only; the same input sends nothing)
//	PATCH /features/groups/{group} {name} → rename a group ("" = the model's name)
//	PUT  /features/{id}/group {group}     → move a feature to another group
func featureRoutes(r chi.Router, m *workspace.Manager) {
	r.Get("/features", withWorkspace(m, func(w http.ResponseWriter, req *http.Request, ws *workspace.Workspace) {
		list, fn, err := narrate.Features(req.Context(), ws.DB())
		if err != nil {
			respond(w, 0, nil, err)
			return
		}
		groups, groupedAt, err := narrate.FeatureGroups(req.Context(), ws.DB(), list)
		if err != nil {
			respond(w, 0, nil, err)
			return
		}
		x, err := terms.Load(req.Context(), ws.DB())
		if err != nil {
			respond(w, 0, nil, err)
			return
		}
		flow.SearchTerms(list, x)
		respond(w, http.StatusOK, map[string]any{"features": list, "namedAt": fn.GeneratedAt, "groups": groups, "groupedAt": groupedAt}, nil)
	}))
	r.Get("/features/{id}", withWorkspace(m, func(w http.ResponseWriter, req *http.Request, ws *workspace.Workspace) {
		list, _, err := narrate.Features(req.Context(), ws.DB())
		if err != nil {
			respond(w, 0, nil, err)
			return
		}
		v, err := flow.FindFeature(req.Context(), ws.DB(), list, chi.URLParam(req, "id"))
		if errors.Is(err, flow.ErrNotFound) {
			writeError(w, http.StatusNotFound, err)
			return
		}
		if err != nil {
			respond(w, 0, nil, err)
			return
		}
		rules := featureRules(req.Context(), ws, v, list)
		respond(w, http.StatusOK, featureView{FeatureView: v, Rules: rules}, nil)
	}))
	r.Post("/features/{id}/rules/narrate", withWorkspace(m, func(w http.ResponseWriter, req *http.Request, ws *workspace.Workspace) {
		if !standaloneOnly(w, req, ws) {
			return
		}
		list, _, err := narrate.Features(req.Context(), ws.DB())
		if err != nil {
			respond(w, 0, nil, err)
			return
		}
		i := slices.IndexFunc(list, func(f flow.Feature) bool { return f.ID == chi.URLParam(req, "id") })
		if i < 0 {
			writeError(w, http.StatusNotFound, flow.ErrNotFound)
			return
		}
		var ids []string
		for _, id := range list[i].Cards {
			if c, err := cards.Get(req.Context(), ws.DB(), id); err == nil {
				if _, ok := ruleSentence(c, list); !ok {
					ids = append(ids, id)
				}
			}
		}
		if len(ids) == 0 {
			respond(w, http.StatusOK, map[string]any{"job": nil}, nil)
			return
		}
		job, _, err := ws.Jobs.Enqueue(req.Context(), narrate.JobKind, ws.ID,
			narrate.JobInput{WorkspaceID: ws.ID, Points: []string{"L2"}, Cards: ids}, "narrate:"+id.New())
		respond(w, http.StatusAccepted, map[string]any{"job": job, "cards": len(ids)}, err)
	}))
	r.Post("/features/names", withWorkspace(m, func(w http.ResponseWriter, req *http.Request, ws *workspace.Workspace) {
		if !standaloneOnly(w, req, ws) {
			return
		}
		store, err := llmSecrets(ws.DB())
		if err != nil {
			respond(w, 0, nil, err)
			return
		}
		fn, err := narrate.NameFeaturesNow(req.Context(), ws.DB(), journeyClient(ws.DB(), store))
		if err != nil {
			writeLLMError(w, req, err)
			return
		}
		respond(w, http.StatusOK, fn, nil)
	}))
	r.Post("/features/groups", withWorkspace(m, func(w http.ResponseWriter, req *http.Request, ws *workspace.Workspace) {
		if !standaloneOnly(w, req, ws) {
			return
		}
		store, err := llmSecrets(ws.DB())
		if err != nil {
			respond(w, 0, nil, err)
			return
		}
		d, err := narrate.GroupFeaturesNow(req.Context(), ws.DB(), journeyClient(ws.DB(), store))
		if err != nil {
			writeLLMError(w, req, err)
			return
		}
		respond(w, http.StatusOK, map[string]any{"groups": len(d.Groups), "groupedAt": d.GeneratedAt}, nil)
	}))
	r.Patch("/features/groups/{group}", withWorkspace(m, func(w http.ResponseWriter, req *http.Request, ws *workspace.Workspace) {
		var body struct {
			Name string `json:"name"`
		}
		if !decode(w, req, &body) {
			return
		}
		groupEdit(w, narrate.RenameFeatureGroup(req.Context(), ws.DB(), chi.URLParam(req, "group"), body.Name))
	}))
	r.Put("/features/{id}/group", withWorkspace(m, func(w http.ResponseWriter, req *http.Request, ws *workspace.Workspace) {
		var body struct {
			Group string `json:"group"`
		}
		if !decode(w, req, &body) {
			return
		}
		list, _, err := narrate.Features(req.Context(), ws.DB())
		if err != nil {
			respond(w, 0, nil, err)
			return
		}
		fid := chi.URLParam(req, "id")
		if !slices.ContainsFunc(list, func(f flow.Feature) bool { return f.ID == fid }) {
			writeError(w, http.StatusNotFound, flow.ErrNotFound)
			return
		}
		groupEdit(w, narrate.MoveFeature(req.Context(), ws.DB(), fid, body.Group))
	}))
}

func groupEdit(w http.ResponseWriter, err error) {
	if errors.Is(err, narrate.ErrNoGroup) {
		writeError(w, http.StatusNotFound, err)
		return
	}
	respond(w, http.StatusOK, map[string]any{"ok": err == nil}, err)
}

type featureView struct {
	flow.FeatureView
	Rules []featureRule `json:"rules"`
}

// featureRule is what to watch out for: rule cards that read as the same
// sentence, merged — "<condition>이면 <feature>이(가) 막혀요" when the card
// is an error message — with the functions that check it.
type featureRule struct {
	ID       string            `json:"id"`
	Text     string            `json:"text"`
	Readable bool              `json:"readable"` // false: only the code title in words
	Status   string            `json:"status"`
	Cards    []string          `json:"cards"`
	Where    []flow.CheckPlace `json:"where"`  // functions that check it
	Tested   bool              `json:"tested"` // a test is among its evidence
}

func featureRules(ctx context.Context, ws *workspace.Workspace, v flow.FeatureView, list []flow.Feature) []featureRule {
	rules := []featureRule{}
	at := map[string]int{}
	for _, ch := range v.Checks {
		c, err := cards.Get(ctx, ws.DB(), ch.Card)
		if err != nil {
			continue // archived since the index was built
		}
		text, readable := ruleSentence(c, list)
		if readable {
			text, _ = flow.Blocked(text, v.Name)
		}
		tested := slices.ContainsFunc(c.Claims, func(cl cards.Claim) bool { return cl.Form == "test" && cl.Status != "rejected" })
		if i, ok := at[text]; ok {
			r := &rules[i]
			r.Cards = append(r.Cards, c.ID)
			r.Tested = r.Tested || tested
			for _, w := range ch.Where {
				if !slices.Contains(r.Where, w) {
					r.Where = append(r.Where, w)
				}
			}
			continue
		}
		at[text] = len(rules)
		rules = append(rules, featureRule{ID: c.ID, Text: text, Readable: readable, Status: string(c.Status),
			Cards: []string{c.ID}, Where: slices.Clone(ch.Where), Tested: tested})
	}
	return rules
}

// ruleSentence is a rule card as a sentence a person reads: the model's
// sentence, else its title with code words turned into feature names. false
// when it still names code (then it is folded and can be narrated).
func ruleSentence(c cards.Card, list []flow.Feature) (string, bool) {
	text, ok := review.Sentence(c)
	if t, done := flow.RuleTitle(text, list); done {
		return t, true
	}
	return text, ok && !review.HasCodeWord(text)
}
