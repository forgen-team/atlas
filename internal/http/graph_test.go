package httpapi

import (
	"context"
	"encoding/json"
	"net/http"
	"path/filepath"
	"testing"

	"github.com/forgen-team/atlas/internal/extract"
	"github.com/forgen-team/atlas/internal/graph"
	"github.com/forgen-team/atlas/internal/jobs"
	"github.com/forgen-team/atlas/internal/snapshot"
	"github.com/forgen-team/atlas/internal/store"
	"github.com/forgen-team/atlas/internal/workspace"
	"github.com/forgen-team/atlas/migrations"
)

// Sync chains extract, extract chains graph; the map reads answer.
func TestGraphAPI(t *testing.T) {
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

	var mv graph.MapView
	if code := send(t, h, "GET", "/v1/workspaces/acme/map?group=repo", "", &mv); code != http.StatusOK || len(mv.Groups) != 1 ||
		len(mv.Groups[0].Components) != 1 || mv.Totals.Routes != 1 {
		t.Fatalf("map: %d %+v", code, mv)
	}
	id := mv.Groups[0].Components[0].ID
	var cv graph.ComponentView
	if code := send(t, h, "GET", "/v1/workspaces/acme/components/"+id, "", &cv); code != http.StatusOK || cv.Detail.RouteCount != 1 || cv.SystemCardID == "" {
		t.Errorf("component: %d %+v", code, cv)
	}
	var nb graph.Neighborhood
	if code := send(t, h, "GET", "/v1/workspaces/acme/components/"+id+"/graph?depth=2", "", &nb); code != http.StatusOK || len(nb.Nodes) != 1 || nb.Depth != 2 {
		t.Errorf("graph: %d %+v", code, nb)
	}
	var sc graph.Scope
	if code := send(t, h, "GET", "/v1/workspaces/acme/coverage", "", &sc); code != http.StatusOK || len(sc.Sources) != 1 || sc.Unseen[extract.UnseenHTTPUnmatched] != 1 {
		t.Errorf("coverage: %d %+v", code, sc)
	}
	if code := send(t, h, "GET", "/v1/workspaces/acme/components/nope", "", nil); code != http.StatusNotFound {
		t.Errorf("unknown component: %d", code)
	}
	if code := send(t, h, "GET", "/v1/workspaces/acme/components/nope/graph", "", nil); code != http.StatusNotFound {
		t.Errorf("unknown component graph: %d", code)
	}
	if code := send(t, h, "GET", "/v1/workspaces/acme/map?group=x", "", nil); code != http.StatusBadRequest {
		t.Errorf("bad group: %d", code)
	}
	checkAreaEdits(t, h, id)
}

// A person makes an area, pins the component to it (shown at once), renames
// it and unpins the component.
func checkAreaEdits(t *testing.T, h http.Handler, id string) {
	t.Helper()
	base := "/v1/workspaces/acme"
	var a graph.Area
	if code := send(t, h, "POST", base+"/areas", `{"name":"결제"}`, &a); code != http.StatusCreated || a.Name != "결제" || !a.Confirmed {
		t.Fatalf("create area: %d %+v", code, a)
	}
	var cv graph.ComponentView
	if code := send(t, h, "PUT", base+"/components/"+id+"/area", `{"areaId":"`+a.ID+`"}`, &cv); code != http.StatusOK ||
		cv.Area == nil || cv.Area.ID != a.ID || cv.AreaBasis != graph.BasisPin {
		t.Fatalf("pin: %d %+v", code, cv.Area)
	}
	var renamed graph.Area
	if code := send(t, h, "PATCH", base+"/areas/"+a.ID, `{"name":"결제·정산"}`, &renamed); code != http.StatusOK || renamed.Name != "결제·정산" {
		t.Errorf("rename: %d %+v", code, renamed)
	}
	cv = graph.ComponentView{}
	if code := send(t, h, "DELETE", base+"/components/"+id+"/area", "", &cv); code != http.StatusOK || cv.Area != nil || cv.AreaBasis != "" {
		t.Errorf("unpin: %d %+v %q", code, cv.Area, cv.AreaBasis)
	}
	for _, tc := range []struct {
		method, path, body string
		status             int
	}{
		{"PUT", "/components/" + id + "/area", `{"areaId":"nope"}`, http.StatusNotFound},
		{"PUT", "/components/nope/area", `{"areaId":"` + a.ID + `"}`, http.StatusNotFound},
		{"PATCH", "/areas/nope", `{"confirmed":true}`, http.StatusNotFound},
		{"POST", "/areas", `{"name":" "}`, http.StatusBadRequest},
		{"POST", "/areas", `{"name":"결제·정산"}`, http.StatusConflict},
		{"PATCH", "/areas/" + a.ID, `{"band":"spine"}`, http.StatusBadRequest},
		{"PUT", "/areas/flow", `{"core":["` + a.ID + `","` + a.ID + `"]}`, http.StatusBadRequest},
		{"PUT", "/areas/flow", `{"core":["nope"]}`, http.StatusNotFound},
	} {
		if code := send(t, h, tc.method, base+tc.path, tc.body, nil); code != tc.status {
			t.Errorf("%s %s: %d, want %d", tc.method, tc.path, code, tc.status)
		}
	}
	// 핵심 흐름 상한(10)을 넘기면 화면이 제 말로 옮길 코드로 답한다.
	var full struct {
		Error struct{ Code string } `json:"error"`
	}
	eleven := `{"core":["c1","c2","c3","c4","c5","c6","c7","c8","c9","c10","c11"]}`
	if code := send(t, h, "PUT", base+"/areas/flow", eleven, &full); code != http.StatusBadRequest || full.Error.Code != "CORE_FLOW_FULL" {
		t.Errorf("flow over the cap: %d %q", code, full.Error.Code)
	}
	checkAreaBoard(t, h, a.ID)
}

// 영역 정하기: role · band · order are saved (and confirm), the core flow line
// is stored in one go, and GET /areas reads them with no draft yet.
func checkAreaBoard(t *testing.T, h http.Handler, areaID string) {
	t.Helper()
	base := "/v1/workspaces/acme"
	var a graph.Area
	if code := send(t, h, "PATCH", base+"/areas/"+areaID, `{"role":"배송비를 받아요","band":"support"}`, &a); code != http.StatusOK ||
		a.Role != "배송비를 받아요" || a.Band != graph.BandSupport {
		t.Errorf("role·band: %d %+v", code, a)
	}
	var flow struct{ Areas []graph.Area }
	if code := send(t, h, "PUT", base+"/areas/flow", `{"core":["`+areaID+`"]}`, &flow); code != http.StatusOK {
		t.Errorf("flow: %d", code)
	}
	var board struct {
		Areas []struct {
			graph.Area
			Components int             `json:"components"`
			Rules      graph.RuleCount `json:"rules"`
		} `json:"areas"`
		Unassigned []graph.UnassignedComp `json:"unassigned"`
		Draft      *struct{}              `json:"draft"`
	}
	if code := send(t, h, "GET", base+"/areas", "", &board); code != http.StatusOK || len(board.Areas) == 0 || board.Draft != nil {
		t.Fatalf("board: %d %+v", code, board)
	}
	if first := board.Areas[0]; first.ID != areaID || first.Band != graph.BandCore || first.Order != 1 || !first.Confirmed {
		t.Errorf("core first: %+v", first)
	}
	// 제품 지도(§8-7): 같은 영역 값 + 영역별 여정 + 초안
	var product struct {
		Areas    []graph.Area               `json:"areas"`
		Journeys map[string]json.RawMessage `json:"journeys"`
		Draft    *struct{}                  `json:"draft"`
	}
	if code := send(t, h, "GET", base+"/map?level=product", "", &product); code != http.StatusOK || len(product.Areas) != len(board.Areas) ||
		product.Journeys == nil || product.Draft != nil {
		t.Errorf("product map: %d %+v", code, product)
	}
	var services graph.ServiceMap
	if code := send(t, h, "GET", base+"/map?level=services", "", &services); code != http.StatusOK || services.Services == nil || services.Links == nil {
		t.Errorf("services map: %d %+v", code, services)
	}
	var link graph.ServiceLinkDetail
	if code := send(t, h, "GET", base+"/map/services/links?from=a&to=b&kind=http", "", &link); code != http.StatusOK || link.Calls == nil {
		t.Errorf("service link: %d %+v", code, link)
	}
	if code := send(t, h, "GET", base+"/map/services/links?from=a&to=b&kind=import", "", nil); code != http.StatusBadRequest {
		t.Errorf("service link bad kind: %d", code)
	}
}
