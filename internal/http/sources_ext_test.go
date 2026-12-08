package httpapi

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/forgen-team/atlas/internal/connector"
	"github.com/forgen-team/atlas/internal/jobs"
	"github.com/forgen-team/atlas/internal/linkchain"
	"github.com/forgen-team/atlas/internal/secrets"
	"github.com/forgen-team/atlas/internal/store"
	"github.com/forgen-team/atlas/internal/workspace"
	"github.com/forgen-team/atlas/migrations"
)

func TestExternalSourceAPI(t *testing.T) {
	const token = "ATATT3xFfGF0-http-test-token-0000"
	t.Setenv("BB_HTTP_TOKEN", token)
	bb := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if _, p, ok := r.BasicAuth(); !ok || p != token {
			http.Error(w, "no", http.StatusUnauthorized)
			return
		}
		switch r.URL.Path {
		case "/user":
			fmt.Fprint(w, `{"display_name":"Dev"}`)
		case "/repositories/acme/r1":
			fmt.Fprint(w, `{"full_name":"acme/r1"}`)
		case "/repositories/acme/r1/pullrequests":
			fmt.Fprint(w, `{"values":[{"id":1,"title":"SHOP-1","state":"OPEN","updated_on":"2026-09-01T10:00:00.000000+00:00"}]}`)
		default:
			http.NotFound(w, r)
		}
	}))
	defer bb.Close()

	dir := t.TempDir()
	app, err := store.Open(filepath.Join(dir, "atlas.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer app.Close()
	if err := app.Migrate(context.Background(), migrations.Files); err != nil {
		t.Fatal(err)
	}
	handlers := map[string]jobs.Handler{
		connector.JobKind: linkchain.AfterPull(connector.JobHandler(secrets.New(dir).Resolve)),
	}
	m := workspace.NewManager(dir, app, handlers, 2)
	defer m.Close()
	h := NewRouter(RouterDependencies{Store: fakeStore{}, Workspaces: m})

	var ws workspace.Info
	if code := send(t, h, "POST", "/v1/workspaces", `{"name":"acme"}`, &ws); code != http.StatusCreated {
		t.Fatalf("create: %d", code)
	}
	base := "/v1/workspaces/" + ws.ID

	if code := send(t, h, "POST", base+"/sources/ext", `{"kind":"nope","config":{}}`, nil); code != http.StatusBadRequest {
		t.Errorf("unknown kind: %d", code)
	}
	body := fmt.Sprintf(`{"kind":"bitbucket","name":"bb","envVar":"BB_HTTP_NOT_SET","config":{"workspace":"acme","repos":["r1"],"username":"dev@example.com","api_url":%q}}`, bb.URL)
	// QA-06: coded with the variable's name, not the English sentence
	rec := raw(t, h, "POST", base+"/sources/ext", body)
	var refused paramsBody
	if err := json.Unmarshal(rec.Body.Bytes(), &refused); err != nil || rec.Code != http.StatusBadRequest ||
		refused.Error.Code != CodeEnvVarEmpty || refused.Error.Params["name"] != "BB_HTTP_NOT_SET" {
		t.Errorf("unset env var must be refused as ENV_VAR_EMPTY: %d %s", rec.Code, rec.Body.String())
	}
	body = strings.Replace(body, "BB_HTTP_NOT_SET", "BB_HTTP_TOKEN", 1)
	var src struct {
		ID           string `json:"id"`
		CredentialID string `json:"credentialId"`
	}
	if code := send(t, h, "POST", base+"/sources/ext", body, &src); code != http.StatusCreated || src.ID == "" || src.CredentialID == "" {
		t.Fatalf("add: %d %+v", code, src)
	}

	var tested struct {
		OK    bool            `json:"ok"`
		Scope connector.Scope `json:"scope"`
	}
	if code := send(t, h, "POST", base+"/sources/"+src.ID+"/test", "", &tested); code != http.StatusOK || !tested.OK || tested.Scope.Items != 1 {
		t.Fatalf("test: %d %+v", code, tested)
	}
	if code := send(t, h, "POST", base+"/sources/nope/test", "", nil); code != http.StatusNotFound {
		t.Errorf("unknown source: %d", code)
	}

	var pulled struct {
		Job jobs.Job `json:"job"`
	}
	if code := send(t, h, "POST", base+"/sources/"+src.ID+"/pull", "", &pulled); code != http.StatusAccepted {
		t.Fatalf("pull: %d", code)
	}
	w, err := m.Open(context.Background(), ws.ID)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	done, err := w.Jobs.Wait(ctx, []string{pulled.Job.ID})
	if err != nil || done[0].State != jobs.Done {
		t.Fatalf("job: %+v %v", done, err)
	}
	var n int
	if err := w.DB().QueryRow(`SELECT count(*) FROM raw_items WHERE kind = 'pr'`).Scan(&n); err != nil || n != 1 {
		t.Fatalf("pr rows = %d, %v", n, err)
	}
	var raw []byte
	raw, _ = json.Marshal(done[0])
	if strings.Contains(string(raw), token) {
		t.Error("job output contains the token")
	}
}

// fakeClaudeConn stands in for the slack-claude connector (kinds are fixed by the sources.kind CHECK): it must be built with
// an empty secret because such sources have no credential.
type fakeClaudeConn struct{ secret string }

func (f fakeClaudeConn) Test(context.Context) (connector.Scope, error) {
	if f.secret != "" {
		return connector.Scope{}, fmt.Errorf("unexpected secret")
	}
	return connector.Scope{Account: "claude", Items: 2}, nil
}

func (f fakeClaudeConn) Pull(context.Context, string) (connector.Batch, string, error) {
	if f.secret != "" {
		return connector.Batch{}, "", fmt.Errorf("unexpected secret")
	}
	return connector.Batch{Done: true, Items: []connector.Item{{Kind: "issue", ExternalID: "X-1", Title: "t", Body: "b",
		CreatedAt: "2026-09-01T10:00:00.000Z", UpdatedAt: "2026-09-01T10:00:00.000Z"}}}, "c1", nil
}

func TestNeedsToken(t *testing.T) {
	for kind, want := range map[string]bool{"jira": true, "bitbucket": true, "jira-claude": false, "notion-claude": false, "github": true, "github-gh": false} {
		if got := NeedsToken(kind); got != want {
			t.Errorf("NeedsToken(%q) = %v, want %v", kind, got, want)
		}
	}
}

func TestExternalSourceViaClaudeNeedsNoToken(t *testing.T) {
	connector.Register("slack-claude", func(src connector.Source, secret string) (connector.Connector, error) {
		return fakeClaudeConn{secret: secret}, nil
	})
	dir := t.TempDir()
	app, err := store.Open(filepath.Join(dir, "atlas.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer app.Close()
	if err := app.Migrate(context.Background(), migrations.Files); err != nil {
		t.Fatal(err)
	}
	handlers := map[string]jobs.Handler{connector.JobKind: connector.JobHandler(secrets.New(dir).Resolve)}
	m := workspace.NewManager(dir, app, handlers, 2)
	defer m.Close()
	h := NewRouter(RouterDependencies{Store: fakeStore{}, Workspaces: m})

	var ws workspace.Info
	if code := send(t, h, "POST", "/v1/workspaces", `{"name":"acme"}`, &ws); code != http.StatusCreated {
		t.Fatalf("create: %d", code)
	}
	base := "/v1/workspaces/" + ws.ID

	var src struct {
		ID           string `json:"id"`
		CredentialID string `json:"credentialId"`
	}
	if code := send(t, h, "POST", base+"/sources/ext", `{"kind":"slack-claude","name":"fc","config":{"projects":["SHOP"]}}`, &src); code != http.StatusCreated || src.ID == "" || src.CredentialID != "" {
		t.Fatalf("add: %d %+v", code, src)
	}
	var tested struct {
		OK    bool            `json:"ok"`
		Scope connector.Scope `json:"scope"`
	}
	if code := send(t, h, "POST", base+"/sources/"+src.ID+"/test", "", &tested); code != http.StatusOK || !tested.OK || tested.Scope.Items != 2 {
		t.Fatalf("test: %d %+v", code, tested)
	}
	var pulled struct {
		Job jobs.Job `json:"job"`
	}
	if code := send(t, h, "POST", base+"/sources/"+src.ID+"/pull", "", &pulled); code != http.StatusAccepted {
		t.Fatalf("pull: %d", code)
	}
	w, err := m.Open(context.Background(), ws.ID)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	done, err := w.Jobs.Wait(ctx, []string{pulled.Job.ID})
	if err != nil || done[0].State != jobs.Done {
		t.Fatalf("job: %+v %v", done, err)
	}
	var n int
	if err := w.DB().QueryRow(`SELECT count(*) FROM raw_items WHERE kind = 'issue'`).Scan(&n); err != nil || n != 1 {
		t.Fatalf("issue rows = %d, %v", n, err)
	}
}
