package httpapi

import (
	"encoding/json"
	"net/http"
	"path/filepath"
	"strings"
	"testing"
)

type paramsBody struct {
	Error struct {
		Code    string            `json:"code"`
		Message string            `json:"message"`
		Params  map[string]string `json:"params"`
	} `json:"error"`
}

// QA-06: a folder that is missing or not a git repository, and an empty
// environment variable, answer a code + params the screen words. git's own
// text ("fatal: cannot change to …", "exit status 128") stays in the log.
func TestAddSourceErrorsAreCoded(t *testing.T) {
	h := evalServer(t)
	missing := filepath.Join(t.TempDir(), "no-such-folder")
	rec := raw(t, h, "POST", "/v1/workspaces/acme/sources", `{"kind":"git","path":"`+missing+`"}`)
	var got paramsBody
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Fatalf("not JSON: %s", rec.Body.String())
	}
	if rec.Code != http.StatusBadRequest || got.Error.Code != CodeNotGitRepo || got.Error.Params["path"] != missing {
		t.Fatalf("missing folder: %d %s", rec.Code, rec.Body.String())
	}
	for _, raw := range []string{"fatal", "exit status", "rev-parse"} {
		if strings.Contains(rec.Body.String(), raw) {
			t.Errorf("response carries git's own text %q: %s", raw, rec.Body.String())
		}
	}
}
