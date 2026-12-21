package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"sync"

	"github.com/go-chi/chi/v5"

	"github.com/forgen-team/atlas/internal/cards"
	"github.com/forgen-team/atlas/internal/filerole"
	"github.com/forgen-team/atlas/internal/flow"
	"github.com/forgen-team/atlas/internal/id"
	"github.com/forgen-team/atlas/internal/jsonx"
	"github.com/forgen-team/atlas/internal/narrate"
	"github.com/forgen-team/atlas/internal/review"
	"github.com/forgen-team/atlas/internal/terms"
	"github.com/forgen-team/atlas/internal/workspace"
)

// featureRoutes mounts the business features (재설계 시안 v2) under /v1/workspaces/{ws}:
//
//	GET  /features        → {features, namedAt} — every feature, most used first
//	GET  /features/{id}   → the feature, its chart, linked features and its rules as sentences
//	POST /features/{id}/explain → make the feature explanation (L12, synchronous; the same input is not sent again)
//	POST /features/{id}/rules/narrate → a narrate job (L2) over its rules that read only as code (202)
//	POST /features/names  → the model's business names (S only; the same input sends nothing)
//	POST /features/groups → the model's business groups (S only; the same input sends nothing)
//	PATCH /features/groups/{group} {name} → rename a group ("" = the model's name)
//	PUT  /features/{id}/group {group}     → move a feature to another group
//	GET  /feature-map     → the groups and the ties the code shows between their features (flow.FeatureMap)
func featureRoutes(r chi.Router, m *workspace.Manager) {
	r.Get("/feature-map", withWorkspace(m, func(w http.ResponseWriter, req *http.Request, ws *workspace.Workspace) {
		list, _, err := narrate.Features(req.Context(), ws.DB())
		if err != nil {
			respond(w, 0, nil, err)
			return
		}
		groups, _, err := narrate.FeatureGroups(req.Context(), ws.DB(), list)
		if err != nil {
			respond(w, 0, nil, err)
			return
		}
		events, err := flow.EventLinks(req.Context(), ws.DB())
		if err != nil {
			respond(w, 0, nil, err)
			return
		}
		respond(w, http.StatusOK, flow.BuildFeatureMap(list, groups, events), nil)
	}))
	r.Get("/features", withWorkspace(m, func(w http.ResponseWriter, req *http.Request, ws *workspace.Workspace) {
		keep := !filerole.IncludeNoise(req.Context())
		if keep {
			if body, ok := lastFeatureList(m, ws.ID); ok && !featureListFresh(req.Context(), ws, m) {
				writeFeatureList(w, body, true)
				return
			}
		}
		body, err := featureListBody(req.Context(), ws)
		if err != nil {
			respond(w, 0, nil, err)
			return
		}
		if keep {
			keepFeatureList(m, ws.ID, body)
		}
		writeFeatureList(w, body, false)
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
		ex, err := narrate.FeatureExplanationOf(req.Context(), ws.DB(), v.ID)
		if err != nil {
			respond(w, 0, nil, err)
			return
		}
		var status narrate.FeatureExplanationStatus
		for _, f := range list {
			if f.ID == v.ID {
				if status, err = narrate.ExplanationStatus(req.Context(), ws.DB(), f); err != nil {
					respond(w, 0, nil, err)
					return
				}
			}
		}
		respond(w, http.StatusOK, featureView{FeatureView: v, Rules: rules, Explanation: ex, ExplanationStatus: status}, nil)
	}))
	r.Post("/features/{id}/explain", withWorkspace(m, func(w http.ResponseWriter, req *http.Request, ws *workspace.Workspace) {
		if !standaloneOnly(w, req, ws) {
			return
		}
		store, err := llmSecrets(ws.DB())
		if err != nil {
			respond(w, 0, nil, err)
			return
		}
		res, err := narrate.NarrateFeatures(req.Context(), ws.DB(), journeyClient(ws.DB(), store), 0, []string{chi.URLParam(req, "id")})
		switch {
		case err != nil:
			respond(w, 0, nil, err)
		case res.Stopped != nil:
			writeLLMError(w, req, res.Stopped)
		case res.Failed > 0:
			writeErrorBody(w, http.StatusBadGateway, "GEN_NO_STEPS", "could not write a feature explanation with evidence", nil)
		default:
			respond(w, http.StatusOK, map[string]int{"done": res.Done}, nil)
		}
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
	// Explanation: the feature explained per asked-about question (L12), when made
	Explanation       *narrate.FeatureExplanation      `json:"explanation,omitempty"`
	ExplanationStatus narrate.FeatureExplanationStatus `json:"explanationStatus"`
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

// lastFeatures is the last feature list answered per workspace, in memory
// and in <data dir>/cache/features-<workspace>.json. While the code index
// under it is built again (a restart, a full copy swapped in, new snapshots)
// the list answers at once from here instead of waiting for the build.
var lastFeatures = struct {
	sync.Mutex
	byWS     map[string][]byte
	building map[string]bool
}{byWS: map[string][]byte{}, building: map[string]bool{}}

func featureListFile(m *workspace.Manager, wsID string) string {
	return filepath.Join(m.DataDir(), "cache", "features-"+wsID+".json")
}

func lastFeatureList(m *workspace.Manager, wsID string) ([]byte, bool) {
	lastFeatures.Lock()
	defer lastFeatures.Unlock()
	if b, ok := lastFeatures.byWS[wsID]; ok {
		return b, true
	}
	b, err := os.ReadFile(featureListFile(m, wsID))
	if err != nil || !json.Valid(b) {
		return nil, false
	}
	lastFeatures.byWS[wsID] = b
	return b, true
}

func keepFeatureList(m *workspace.Manager, wsID string, body []byte) {
	lastFeatures.Lock()
	defer lastFeatures.Unlock()
	lastFeatures.byWS[wsID] = body
	p := featureListFile(m, wsID)
	if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
		log.Printf("keep feature list: %v", err)
		return
	}
	tmp := p + ".tmp"
	if err := os.WriteFile(tmp, body, 0o600); err != nil {
		log.Printf("keep feature list: %v", err)
		return
	}
	if err := os.Rename(tmp, p); err != nil {
		log.Printf("keep feature list: %v", err)
	}
}

// featureListFresh: the list can be built now without waiting — no build of
// it is under way (at start, after a full copy is swapped in, the warm-up
// builds it) and its code index is built. An unbuilt index starts the build
// behind.
func featureListFresh(ctx context.Context, ws *workspace.Workspace, m *workspace.Manager) bool {
	lastFeatures.Lock()
	building := lastFeatures.building[ws.ID]
	lastFeatures.Unlock()
	if building {
		return false
	}
	if ready, err := flow.Ready(ctx, ws.DB()); err != nil || ready {
		return true
	}
	go func() { _ = BuildFeatureList(context.Background(), m, ws) }()
	return false
}

// featureListBody is what GET /features answers with.
func featureListBody(ctx context.Context, ws *workspace.Workspace) ([]byte, error) {
	list, fn, err := narrate.Features(ctx, ws.DB())
	if err != nil {
		return nil, err
	}
	groups, groupedAt, err := narrate.FeatureGroups(ctx, ws.DB(), list)
	if err != nil {
		return nil, err
	}
	x, err := terms.Load(ctx, ws.DB())
	if err != nil {
		return nil, err
	}
	flow.SearchTerms(list, x)
	return json.Marshal(jsonx.EmptySlices(map[string]any{"features": list, "namedAt": fn.GeneratedAt, "groups": groups, "groupedAt": groupedAt}))
}

// BuildFeatureList builds ws's feature list (and the indexes under it) and
// keeps it, one build per workspace at a time; meanwhile GET /features
// answers with the list kept before. The warm-up at start and after a full
// copy is swapped in runs it, and a request that found the index unbuilt.
func BuildFeatureList(ctx context.Context, m *workspace.Manager, ws *workspace.Workspace) error {
	lastFeatures.Lock()
	if lastFeatures.building[ws.ID] {
		lastFeatures.Unlock()
		return nil
	}
	lastFeatures.building[ws.ID] = true
	lastFeatures.Unlock()
	defer func() {
		lastFeatures.Lock()
		delete(lastFeatures.building, ws.ID)
		lastFeatures.Unlock()
	}()
	body, err := featureListBody(ctx, ws)
	if err != nil {
		log.Printf("features %s: %v", ws.Name, err)
		return err
	}
	keepFeatureList(m, ws.ID, body)
	return nil
}

// writeFeatureList answers the list body; stale marks one kept from before
// the index now being built.
func writeFeatureList(w http.ResponseWriter, body []byte, stale bool) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	if stale {
		w.Header().Set("X-Atlas-Stale", "1")
	}
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(body)
}
