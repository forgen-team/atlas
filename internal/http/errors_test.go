package httpapi

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"testing"

	"github.com/forgen-team/atlas/internal/collectnow"
	"github.com/forgen-team/atlas/internal/workspace"
)

// TestErrorShape: every refusal is {"error": {code, message}} with both set,
// whatever produced it (bad JSON, unknown workspace, a bad query value, an
// invalid import with its extra "lines").
func TestErrorShape(t *testing.T) {
	h := evalServer(t) // has workspace "acme"
	for _, c := range []struct {
		method, target, body string
		status               int
		code                 string
	}{
		{"GET", "/v1/workspaces/nope/cards", "", http.StatusNotFound, "WORKSPACE_NOT_FOUND"},
		{"POST", "/v1/workspaces", "{", http.StatusBadRequest, CodeInvalidBody},
		{"GET", "/v1/workspaces/acme/policy-candidates?limit=0", "", http.StatusBadRequest, CodeBadRequest},
		{"GET", "/v1/no-such-path", "", http.StatusNotFound, "ROUTE_NOT_FOUND"},
		{"GET", "/v1/workspaces/acme/eval/runs/nope/report?format=html", "", http.StatusBadRequest, CodeBadRequest},
		{"POST", "/v1/workspaces/acme/eval/items/import", "type,question,expected\nnot-a-type,q,\n", http.StatusBadRequest, "INVALID_ITEMS"},
	} {
		rec := raw(t, h, c.method, c.target, c.body)
		var body struct {
			Error *struct {
				Code    string `json:"code"`
				Message string `json:"message"`
			} `json:"error"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil || body.Error == nil {
			t.Errorf("%s %s: not the error shape: %d %s", c.method, c.target, rec.Code, rec.Body.String())
			continue
		}
		if rec.Code != c.status || body.Error.Code != c.code || body.Error.Message == "" {
			t.Errorf("%s %s: %d %+v, want %d %s", c.method, c.target, rec.Code, *body.Error, c.status, c.code)
		}
	}
}

func TestDescribe(t *testing.T) {
	for _, c := range []struct {
		status    int
		err       error
		code, msg string
	}{
		{http.StatusBadRequest, errors.New("limit must be a number"), CodeBadRequest, "limit must be a number"},
		{http.StatusInternalServerError, errors.New("boom"), CodeInternal, "boom"},
		{http.StatusTeapot, errors.New("x"), CodeBadRequest, "x"},
		{http.StatusConflict, apiError("HINT_DISMISS_ONLY", "only dismissed"), "HINT_DISMISS_ONLY", "only dismissed"},
		{http.StatusNotFound, fmt.Errorf("open: %w", workspace.ErrNotFound), "WORKSPACE_NOT_FOUND", "open: " + workspace.ErrNotFound.Error()},
		// a domain error with Korean text answers the English message
		{http.StatusConflict, collectnow.ErrBusy, "COLLECT_BUSY", "a collection is already running for this workspace"},
	} {
		code, msg := describe(c.status, c.err)
		if code != c.code || msg != c.msg {
			t.Errorf("describe(%d, %v) = %s %q, want %s %q", c.status, c.err, code, msg, c.code, c.msg)
		}
	}
}
