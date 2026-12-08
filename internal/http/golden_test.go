package httpapi

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/forgen-team/atlas/internal/golden"
)

func TestGoldenJudgeUndoExportImport(t *testing.T) {
	h := auditServer(t)
	rec := raw(t, h, http.MethodGet, "/v1/workspaces/acme/golden/queue?seed=s&policy=5", "")
	var q golden.Queue
	if rec.Code != http.StatusOK || json.Unmarshal(rec.Body.Bytes(), &q) != nil || len(q.Progress) != 3 || q.Params.Policy != 5 {
		t.Fatalf("queue = %d %s", rec.Code, rec.Body)
	}
	if rec = raw(t, h, http.MethodGet, "/v1/workspaces/acme/golden/queue?policy=x", ""); rec.Code != http.StatusBadRequest {
		t.Fatalf("bad param = %d", rec.Code)
	}
	rec = raw(t, h, http.MethodPut, "/v1/workspaces/acme/golden/judgments", `{"kind":"policy","key":"k1","ref":{"path":"a.ts","line":3},"verdict":"confirmed","note":"n"}`)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"origin":"local"`) {
		t.Fatalf("judge = %d %s", rec.Code, rec.Body)
	}
	if rec = raw(t, h, http.MethodPut, "/v1/workspaces/acme/golden/judgments", `{"kind":"policy","key":"k1","verdict":"yes"}`); rec.Code != http.StatusBadRequest {
		t.Fatalf("bad verdict = %d", rec.Code)
	}
	rec = raw(t, h, http.MethodGet, "/v1/workspaces/acme/golden/export", "")
	file := rec.Body.String()
	if rec.Code != http.StatusOK || !strings.Contains(file, `"set": "workspace"`) || strings.Contains(file, `"note"`) {
		t.Fatalf("export = %d %s", rec.Code, file)
	}
	rec = raw(t, h, http.MethodPost, "/v1/workspaces/acme/golden/judgments/undo", `{"kind":"policy","key":"k1"}`)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"judgment":null`) {
		t.Fatalf("undo = %d %s", rec.Code, rec.Body)
	}
	if rec = raw(t, h, http.MethodPost, "/v1/workspaces/acme/golden/judgments/undo", `{"kind":"policy","key":"k1"}`); rec.Code != http.StatusNotFound {
		t.Fatalf("undo nothing = %d", rec.Code)
	}
	rec = raw(t, h, http.MethodPost, "/v1/workspaces/acme/golden/import", file)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"added":1`) {
		t.Fatalf("import = %d %s", rec.Code, rec.Body)
	}
	if rec = raw(t, h, http.MethodPost, "/v1/workspaces/acme/golden/import", `{"format":"atlas-golden-judgments","version":1,"set":"demo"}`); rec.Code != http.StatusBadRequest {
		t.Fatalf("demo import = %d", rec.Code)
	}
}
