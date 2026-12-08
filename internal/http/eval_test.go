package httpapi

import (
	"context"
	"database/sql"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/forgen-team/atlas/internal/egress"
	"github.com/forgen-team/atlas/internal/eval"
	"github.com/forgen-team/atlas/internal/impact"
	"github.com/forgen-team/atlas/internal/jobs"
	"github.com/forgen-team/atlas/internal/store"
	"github.com/forgen-team/atlas/internal/workspace"
	"github.com/forgen-team/atlas/migrations"
)

func evalServer(t *testing.T) http.Handler {
	t.Helper()
	ctx := context.Background()
	dir := t.TempDir()
	app, err := store.Open(filepath.Join(dir, "atlas.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = app.Close() })
	if err := app.Migrate(ctx, migrations.Files); err != nil {
		t.Fatal(err)
	}
	none := func(*sql.DB) *egress.Client { return nil }
	handlers := map[string]jobs.Handler{eval.JobKind: eval.JobHandler(none), impact.JobKind: impact.JobHandler(none)}
	m := workspace.NewManager(dir, app, handlers, 1)
	t.Cleanup(func() {
		if err := m.Close(); err != nil {
			t.Error(err)
		}
	})
	info, err := m.Create(ctx, "acme")
	if err != nil {
		t.Fatal(err)
	}
	ws, err := m.Open(ctx, info.ID)
	if err != nil {
		t.Fatal(err)
	}
	impactFixture(t, ws.DB())
	return NewRouter(RouterDependencies{Store: fakeStore{}, Workspaces: m})
}

func raw(t *testing.T, h http.Handler, method, target, body string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(method, target, strings.NewReader(body))
	req.Host = "127.0.0.1:4720"
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

const evalBase = "/v1/workspaces/acme/eval"

func TestEvalItemsAPI(t *testing.T) {
	h := evalServer(t)
	var it eval.Item
	if code := send(t, h, "POST", evalBase+"/items", `{"type":"flow","question":"f 는 누가 부르나","expected":"g","answerable":true}`, &it); code != http.StatusCreated || it.ID == "" {
		t.Fatalf("create: %d %+v", code, it)
	}
	if code := send(t, h, "POST", evalBase+"/items", `{"type":"nope","question":"x"}`, nil); code != http.StatusBadRequest {
		t.Errorf("bad type: %d", code)
	}
	it.Note = "예시 문항"
	if code := send(t, h, "PUT", evalBase+"/items/"+it.ID, `{"type":"flow","question":"f 는 누가 부르나","expected":"g","answerable":true,"note":"예시 문항"}`, &it); code != http.StatusOK || it.Note != "예시 문항" {
		t.Fatalf("update: %d %+v", code, it)
	}
	bad := raw(t, h, "POST", evalBase+"/items/import?format=csv", "type,question\nflow,\n")
	if bad.Code != http.StatusBadRequest || !strings.Contains(bad.Body.String(), `"lines"`) {
		t.Fatalf("bad import: %d %s", bad.Code, bad.Body)
	}
	var res eval.ImportResult
	if code := send(t, h, "POST", evalBase+"/items/import", "type,question,expected\ntrap,배포 승인자는?,\npolicy,규칙?,x\n", &res); code != http.StatusOK || res.Created != 2 {
		t.Fatalf("import: %d %+v", code, res)
	}
	var list struct {
		Items        []eval.Item
		Distribution []eval.Distribution
	}
	if code := send(t, h, "GET", evalBase+"/items", "", &list); code != http.StatusOK || len(list.Items) != 3 || len(list.Distribution) != 6 ||
		list.Distribution[0].Count != 1 || list.Distribution[1].Target != 10 {
		t.Fatalf("list: %d %+v", code, list)
	}
	exp := raw(t, h, "GET", evalBase+"/items/export?format=csv", "")
	if exp.Code != http.StatusOK || !strings.HasPrefix(exp.Header().Get("Content-Type"), "text/csv") || !strings.Contains(exp.Body.String(), "배포 승인자는?") {
		t.Fatalf("export: %d %s", exp.Code, exp.Body)
	}
	if code := send(t, h, "DELETE", evalBase+"/items/"+it.ID, "", nil); code != http.StatusNoContent {
		t.Errorf("delete: %d", code)
	}
	if code := send(t, h, "DELETE", evalBase+"/items/"+it.ID, "", nil); code != http.StatusNotFound {
		t.Errorf("delete again: %d", code)
	}
}

func TestEvalRunAPI(t *testing.T) {
	h := evalServer(t)
	var imp eval.Item
	send(t, h, "POST", evalBase+"/items", `{"type":"impact","question":"f 를 바꾸면 어디가 깨지나","expected":"g","answerable":true,
		"change":["src/a.ts#f"],"breaks":["src/b.ts#g","src/c.ts"]}`, &imp)
	send(t, h, "POST", evalBase+"/items", `{"type":"trap","question":"배포 승인 회의 주기는"}`, nil)
	var run eval.Run
	if code := send(t, h, "POST", evalBase+"/runs", `{"pilot":true,"repeat":2,"noLlm":true}`, &run); code != http.StatusAccepted || run.State != eval.StateQueued || run.Total != 2 {
		t.Fatalf("start: %d %+v", code, run)
	}
	d := waitEval(t, h, run.ID)
	r0 := d.Results[0]
	if r0.Turn == nil || r0.Turn2ID == "" || r0.ImpactRunID == "" || len(r0.Facts.Breaks) != 2 || !r0.Facts.Breaks[0].Found || r0.Facts.Breaks[1].Found {
		t.Fatalf("impact result = %+v", r0)
	}
	if code := send(t, h, "PUT", evalBase+"/runs/"+run.ID+"/items/"+imp.ID+"/judgment", `{"correctness":"partial","usefulness":4,"saidUnknown":false}`, nil); code != http.StatusOK {
		t.Fatalf("judgment: %d", code)
	}
	if code := send(t, h, "PUT", evalBase+"/runs/"+run.ID+"/items/"+imp.ID+"/judgment", `{"usefulness":9}`, nil); code != http.StatusBadRequest {
		t.Errorf("bad judgment: %d", code)
	}
	var mm struct {
		Run     eval.Run
		Metrics eval.Metrics
	}
	if code := send(t, h, "GET", evalBase+"/runs/"+run.ID+"/metrics", "", &mm); code != http.StatusOK || mm.Metrics.Judged != 1 || mm.Metrics.Pending != 1 {
		t.Fatalf("metrics: %d %+v", code, mm.Metrics)
	}
	for _, x := range mm.Metrics.Metrics {
		if x.Key == eval.MImpactRecall && x.Display != "50% (1/2)" {
			t.Errorf("impact recall = %q", x.Display)
		}
	}
	rep := raw(t, h, "GET", evalBase+"/runs/"+run.ID+"/report?format=md", "")
	if rep.Code != http.StatusOK || !strings.Contains(rep.Body.String(), "합격선 대조표") || !strings.HasPrefix(rep.Header().Get("Content-Type"), "text/markdown") {
		t.Fatalf("report: %d %s", rep.Code, rep.Body)
	}
	var runs struct{ Runs []eval.Run }
	if code := send(t, h, "GET", evalBase+"/runs", "", &runs); code != http.StatusOK || len(runs.Runs) != 1 || runs.Runs[0].Judged != 1 {
		t.Fatalf("runs: %d %+v", code, runs)
	}
	if code := send(t, h, "GET", evalBase+"/runs/NOPE", "", nil); code != http.StatusNotFound {
		t.Errorf("unknown run: %d", code)
	}
}

func waitEval(t *testing.T, h http.Handler, id string) eval.Detail {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for {
		var d eval.Detail
		if code := send(t, h, "GET", evalBase+"/runs/"+id, "", &d); code != http.StatusOK {
			t.Fatalf("get run: %d", code)
		}
		switch d.Run.State {
		case eval.StateDone:
			return d
		case eval.StateFailed:
			t.Fatalf("run failed: %s", d.Run.Error)
		}
		if time.Now().After(deadline) {
			t.Fatalf("run %s still %s", id, d.Run.State)
		}
		time.Sleep(50 * time.Millisecond)
	}
}

func TestEvalDraftNeedsProviderAndConsent(t *testing.T) {
	h := evalServer(t)
	rec := raw(t, h, "POST", "/v1/workspaces/acme/eval/draft", `{"from":["pr"],"max":10}`)
	if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), `"code":"LLM_REQUIRED"`) {
		t.Fatalf("provider none: %d %s", rec.Code, rec.Body.String())
	}
	if rec := raw(t, h, "POST", "/v1/workspaces/acme/eval/draft", `{"from":["wiki"]}`); rec.Code != http.StatusBadRequest {
		t.Fatalf("bad kind: %d %s", rec.Code, rec.Body.String())
	}
}
