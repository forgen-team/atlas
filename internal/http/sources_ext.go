package httpapi

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/http"
	"path/filepath"
	"slices"
	"strings"

	"github.com/go-chi/chi/v5"

	"github.com/forgen-team/atlas/internal/connector"
	"github.com/forgen-team/atlas/internal/connector/bitbucket"
	"github.com/forgen-team/atlas/internal/connector/git"
	"github.com/forgen-team/atlas/internal/connector/github"
	"github.com/forgen-team/atlas/internal/id"
	"github.com/forgen-team/atlas/internal/jobs"
	"github.com/forgen-team/atlas/internal/secrets"
	"github.com/forgen-team/atlas/internal/workspace"
)

// NewExternalSource is the body of POST /v1/workspaces/{ws}/sources/ext.
// The token is saved in the secret store (keychain / sealed file) and never
// returned; EnvVar instead records a reference to an environment variable.
type NewExternalSource struct {
	Kind   string          `json:"kind"`
	Name   string          `json:"name"`
	Config json.RawMessage `json:"config"`
	Token  string          `json:"token,omitempty"`
	EnvVar string          `json:"envVar,omitempty"`
}

// extSourceRoutes mounts the external-source API inside /workspaces/{ws}.
func extSourceRoutes(r chi.Router, m *workspace.Manager) {
	r.Post("/sources/ext", withWorkspace(m, func(w http.ResponseWriter, req *http.Request, ws *workspace.Workspace) {
		var in NewExternalSource
		if !decode(w, req, &in) {
			return
		}
		src, err := AddExternalSource(req.Context(), ws.DB(), ws.ID, in)
		if err != nil {
			writeError(w, http.StatusBadRequest, addSourceError(err))
			return
		}
		writeJSON(w, http.StatusCreated, map[string]any{"id": src.ID, "kind": src.Kind, "name": src.Name,
			"config": src.Config, "credentialId": src.CredentialID})
	}))
	r.Post("/sources/{id}/test", withWorkspace(m, func(w http.ResponseWriter, req *http.Request, ws *workspace.Workspace) {
		scope, err := TestSource(req.Context(), ws.DB(), chi.URLParam(req, "id"))
		switch {
		case errors.Is(err, connector.ErrNotFound):
			writeError(w, http.StatusNotFound, err)
		case err != nil:
			writeJSON(w, http.StatusOK, map[string]any{"ok": false, "error": err.Error()})
		default:
			writeJSON(w, http.StatusOK, map[string]any{"ok": true, "scope": scope})
		}
	}))
	r.Post("/sources/{id}/pull", withWorkspace(m, func(w http.ResponseWriter, req *http.Request, ws *workspace.Workspace) {
		job, err := PullSource(req.Context(), ws, chi.URLParam(req, "id"))
		if errors.Is(err, connector.ErrNotFound) {
			writeError(w, http.StatusNotFound, err)
			return
		}
		respond(w, http.StatusAccepted, map[string]any{"job": job}, err)
	}))
}

// EnvVarEmptyError: the environment variable a source should read its token
// from is empty or not set. The API answers ENV_VAR_EMPTY with the name.
type EnvVarEmptyError struct{ Name string }

func (e *EnvVarEmptyError) Error() string {
	return fmt.Sprintf("environment variable %s is empty or not set", e.Name)
}

// addSourceError turns the failures of adding a source that a person causes
// (a folder that is not a git repository, an empty environment variable) into
// coded errors with params; git's and the OS's own text goes to the log only.
func addSourceError(err error) error {
	var notRepo *git.NotRepoError
	if errors.As(err, &notRepo) {
		log.Printf("api: add source: %v", err)
		return apiErrorParams(CodeNotGitRepo, "the folder is missing or is not a git repository: "+notRepo.Path, map[string]string{"path": notRepo.Path})
	}
	var empty *EnvVarEmptyError
	if errors.As(err, &empty) {
		return apiErrorParams(CodeEnvVarEmpty, err.Error(), map[string]string{"name": empty.Name})
	}
	return err
}

// AddExternalSource registers a non-git source of a registered kind, with
// its token (or environment variable reference) in the secret store.
func AddExternalSource(ctx context.Context, db *sql.DB, workspaceID string, in NewExternalSource) (connector.Source, error) {
	if in.Kind == "git" || !slices.Contains(connector.Kinds(), in.Kind) {
		return connector.Source{}, fmt.Errorf("unsupported kind %q (supported: %v)", in.Kind, connector.Kinds())
	}
	if in.Name == "" {
		in.Name = in.Kind
	}
	cfg, err := prepareConfig(ctx, db, in.Kind, in.Config)
	if err != nil {
		return connector.Source{}, err
	}
	if !NeedsToken(in.Kind) {
		// via-Claude kinds and github-gh read through a login on this machine: no credential.
		return connector.AddSource(ctx, db, workspaceID, in.Kind, in.Name, json.RawMessage(cfg), "")
	}
	store, err := secretStore(db)
	if err != nil {
		return connector.Source{}, err
	}
	if in.EnvVar != "" && store.Getenv(in.EnvVar) == "" {
		return connector.Source{}, &EnvVarEmptyError{Name: in.EnvVar}
	}
	cred, err := store.Save(ctx, db, in.Kind, in.Name, in.Token, in.EnvVar)
	if err != nil {
		return connector.Source{}, err
	}
	src, err := connector.AddSource(ctx, db, workspaceID, in.Kind, in.Name, json.RawMessage(cfg), cred.ID)
	if err != nil {
		if delErr := store.Delete(ctx, db, cred.ID); delErr != nil {
			err = errors.Join(err, delErr)
		}
		return connector.Source{}, err
	}
	return src, nil
}

// NeedsToken reports whether a source of this kind needs a token. Kinds
// ending in "-claude" read through Claude's own connectors and github-gh
// through the gh CLI login, so they need none; the HTTP API and the CLI both
// decide here.
func NeedsToken(kind string) bool {
	return !strings.HasSuffix(kind, "-claude") && kind != github.KindGH
}

// prepareConfig lets a kind check and complete its config before saving.
func prepareConfig(ctx context.Context, db *sql.DB, kind string, raw json.RawMessage) (json.RawMessage, error) {
	if len(raw) == 0 {
		raw = json.RawMessage(`{}`)
	}
	switch kind {
	case bitbucket.Kind:
		return bitbucket.PrepareConfig(ctx, db, raw)
	case github.Kind, github.KindGH:
		return github.PrepareConfig(ctx, db, raw)
	}
	if !json.Valid(raw) {
		return nil, errors.New("config is not valid JSON")
	}
	return raw, nil
}

// TestSource runs the connector's test connection and records when the
// credential was verified together with the scopes it reported.
func TestSource(ctx context.Context, db *sql.DB, sourceID string) (connector.Scope, error) {
	src, err := connector.LoadSource(ctx, db, sourceID)
	if err != nil {
		return connector.Scope{}, err
	}
	secret := ""
	if src.CredentialID != "" {
		store, err := secretStore(db)
		if err != nil {
			return connector.Scope{}, err
		}
		if secret, err = store.Resolve(ctx, db, src.CredentialID); err != nil {
			return connector.Scope{}, err
		}
	}
	c, err := connector.New(src, secret)
	if err != nil {
		return connector.Scope{}, err
	}
	scope, err := c.Test(ctx)
	if err != nil {
		return scope, err
	}
	if src.CredentialID != "" {
		granted, _ := json.Marshal(scope.Granted)
		if _, err := db.ExecContext(ctx, `UPDATE credentials SET verified_at = ?, scopes_json = ? WHERE id = ?`,
			id.Now(), string(granted), src.CredentialID); err != nil {
			return scope, err
		}
	}
	return scope, nil
}

// PullSource queues a pull job for the source (every call queues a new job).
func PullSource(ctx context.Context, ws *workspace.Workspace, sourceID string) (jobs.Job, error) {
	if _, err := connector.LoadSource(ctx, ws.DB(), sourceID); err != nil {
		return jobs.Job{}, err
	}
	job, _, err := ws.Jobs.Enqueue(ctx, connector.JobKind, ws.ID, connector.PullInput{SourceID: sourceID}, "")
	return job, err
}

// secretStore finds the data folder from the workspace database path
// (<data>/workspaces/<id>.db).
func secretStore(db *sql.DB) (*secrets.Store, error) {
	var file string
	if err := db.QueryRow(`SELECT file FROM pragma_database_list WHERE name = 'main'`).Scan(&file); err != nil || file == "" {
		return nil, fmt.Errorf("cannot locate the workspace database file: %v", err)
	}
	return secrets.New(filepath.Dir(filepath.Dir(file))), nil
}
