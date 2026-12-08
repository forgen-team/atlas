package httpapi

import (
	"context"
	"encoding/json"
	"net/http"
	"path/filepath"
	"strings"
	"testing"

	"github.com/forgen-team/atlas/internal/extract"
	"github.com/forgen-team/atlas/internal/graph"
	"github.com/forgen-team/atlas/internal/jobs"
	"github.com/forgen-team/atlas/internal/snapshot"
	"github.com/forgen-team/atlas/internal/store"
	"github.com/forgen-team/atlas/internal/workspace"
	"github.com/forgen-team/atlas/migrations"
)

// QA-01: with AI off there is no area draft, so confirming the areas left
// every band empty and the tour (GET /map?level=product, core band) had no
// core flow — 영역 정하기 ↔ 둘러보기 looped. Confirming the areas must be
// enough to start the tour; a line people set (PUT /areas/flow) still wins.
func TestTourWithoutAI(t *testing.T) {
	t.Setenv("ATLAS_LLM_PROVIDER", "none")
	dir := t.TempDir()
	app, err := store.Open(filepath.Join(dir, "atlas.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer app.Close()
	if err := app.Migrate(context.Background(), migrations.Files); err != nil {
		t.Fatal(err)
	}
	m := workspace.NewManager(dir, app, map[string]jobs.Handler{snapshot.JobKind: snapshot.JobHandler, extract.JobKind: extract.JobHandler,
		graph.JobKind: graph.JobHandler}, 2)
	defer m.Close()
	h := NewRouter(RouterDependencies{Store: fakeStore{}, Workspaces: m})
	send(t, h, "POST", "/v1/workspaces", `{"name":"acme"}`, nil)
	body, _ := json.Marshal(map[string]string{"path": codeRepo(t)})
	send(t, h, "POST", "/v1/workspaces/acme/sources", string(body), nil)
	send(t, h, "POST", "/v1/workspaces/acme/sync", "", nil)
	waitJob(t, h, graph.JobKind)
	base := "/v1/workspaces/acme"

	if code := send(t, h, "POST", base+"/areas/draft", "", nil); code == http.StatusOK {
		t.Fatalf("draft with AI off: %d, want an error", code)
	}
	var mv graph.MapView
	if code := send(t, h, "GET", base+"/map?group=repo", "", &mv); code != http.StatusOK || len(mv.Groups) == 0 || len(mv.Groups[0].Components) == 0 {
		t.Fatalf("map: %d %+v", code, mv)
	}
	comp := mv.Groups[0].Components[0].ID
	var a graph.Area
	if code := send(t, h, "POST", base+"/areas", `{"name":"주문"}`, &a); code != http.StatusCreated {
		t.Fatalf("create area: %d", code)
	}
	send(t, h, "PUT", base+"/components/"+comp+"/area", `{"areaId":"`+a.ID+`"}`, nil)
	// 영역 정하기의 [이대로 확정]: 초안이 없으니 띠 없이 confirmed 만 보낸다
	if code := send(t, h, "PATCH", base+"/areas/"+a.ID, `{"confirmed":true}`, nil); code != http.StatusOK {
		t.Fatalf("confirm: %d", code)
	}

	// QA-07: with an area to draft, the refusal is coded and in words, not the library's "llm: disabled (provider none)"
	rec := raw(t, h, "POST", base+"/areas/draft", "")
	var refused struct {
		Error struct{ Code, Message string } `json:"error"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &refused); err != nil || rec.Code != http.StatusConflict || refused.Error.Code != "LLM_DISABLED" {
		t.Fatalf("draft with AI off: %d %s, want 409 LLM_DISABLED", rec.Code, rec.Body.String())
	}
	if strings.Contains(refused.Error.Message, "provider none") || strings.Contains(refused.Error.Message, "llm:") {
		t.Errorf("draft with AI off shows the library text: %q", refused.Error.Message)
	}
	type tourMap struct {
		Areas    []graph.Area `json:"areas"`
		Draft    *struct{}    `json:"draft"`
		FlowRule bool         `json:"flowRule"`
	}
	core := func(p tourMap) []graph.Area {
		var out []graph.Area
		for _, x := range p.Areas {
			if x.Band == graph.BandCore {
				out = append(out, x)
			}
		}
		return out
	}
	var p tourMap
	if code := send(t, h, "GET", base+"/map?level=product", "", &p); code != http.StatusOK || p.Draft != nil {
		t.Fatalf("product map: %d %+v", code, p)
	}
	if c := core(p); len(c) != 1 || c[0].ID != a.ID || c[0].Order != 1 || !p.FlowRule {
		t.Fatalf("tour core flow without AI: %+v (flowRule %v), want %s first", c, p.FlowRule, a.ID)
	}
	// 읽기용 줄일 뿐 — 영역 정하기(GET /areas)의 값은 그대로
	var board struct {
		Areas []graph.Area `json:"areas"`
	}
	send(t, h, "GET", base+"/areas", "", &board)
	for _, x := range board.Areas {
		if x.ID == a.ID && x.Band != graph.BandNone {
			t.Errorf("rule line was stored: %+v", x)
		}
	}
	// 사람이 정한 줄이 있으면 그 줄 (규칙 줄 없음)
	var b graph.Area
	send(t, h, "POST", base+"/areas", `{"name":"결제"}`, &b)
	if code := send(t, h, "PUT", base+"/areas/flow", `{"core":["`+b.ID+`"]}`, nil); code != http.StatusOK {
		t.Fatalf("flow: %d", code)
	}
	p = tourMap{}
	send(t, h, "GET", base+"/map?level=product", "", &p)
	if c := core(p); len(c) != 1 || c[0].ID != b.ID || p.FlowRule {
		t.Errorf("people's line: %+v (flowRule %v)", c, p.FlowRule)
	}
}
