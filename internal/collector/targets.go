//go:build witems

package collector

// targets.go: what the Mac and the Witems app exchange about the collection
// plan (2026-11-27, chiron's targets rule — the Mac fetches what to do on
// fixed /v1/collect/ paths with its link token):
//
//	POST /v1/collect/inventory  Mac → the git folders it has (no code)
//	GET  /v1/collect/targets    Mac ← the workspaces the owner made in Witems and what each collects
//	POST /v1/collect/report     Mac → what it applied, collected and sent
//
// The owner picks on the Witems screen; the Mac only applies. A workspace the
// owner did not make in Witems is never sent from the targets run.

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"time"

	"github.com/forgen-team/atlas/internal/connector/git"
	"github.com/forgen-team/atlas/internal/i18n"
)

// ManagedKinds are the source kinds a Witems plan chooses (besides git
// folders): the kinds that need no stored token (via-Claude, and github-gh
// through the Mac's gh login), with their usual config. Other kinds (the
// token connectors) are left as they are on the Mac.
var ManagedKinds = []string{"jira-claude", "confluence-claude", "slack-claude", "notion-claude", "bitbucket-claude", "github-gh"}

// IsManagedKind: one of ManagedKinds.
func IsManagedKind(kind string) bool {
	for _, k := range ManagedKinds {
		if k == kind {
			return true
		}
	}
	return false
}

// Inventory is the body of POST /v1/collect/inventory.
type Inventory struct {
	Roots []string `json:"roots"`
	Repos []Repo   `json:"repos"`
	// At is set by the server when it stores the inventory.
	At string `json:"at,omitempty"`
}

// TargetSource is one chosen source of a target: a ManagedKinds kind with
// the config that kind takes (`POST …/sources/ext`).
type TargetSource struct {
	Kind   string          `json:"kind"`
	Config json.RawMessage `json:"config"`
}

// Target is one workspace of the plan. ID is the plan's id; WorkspaceID is
// the Mac workspace it was applied to (as last reported; "" before that). A
// paused target is neither applied nor collected (its data stays).
type Target struct {
	ID          string   `json:"id"`
	Name        string   `json:"name"`
	WorkspaceID string   `json:"workspaceId,omitempty"`
	Paused      bool     `json:"paused,omitempty"`
	Repos       []string `json:"repos"`
	// RepoBases is the base branch per repository path (only of Repos;
	// absent = HEAD's rule). The Mac stores it on the git source (base).
	RepoBases map[string]string `json:"repoBases,omitempty"`
	Sources   []TargetSource    `json:"sources"`
}

// Targets is GET /v1/collect/targets.
type Targets struct {
	Workspaces []Target `json:"workspaces"`
}

// Applied is what applying a target changed on the Mac.
type Applied struct {
	At       string   `json:"at"`
	Created  bool     `json:"created,omitempty"` // the Mac workspace was made for this target
	Renamed  bool     `json:"renamed,omitempty"`
	Added    int      `json:"added"`
	Enabled  int      `json:"enabled"`
	Disabled int      `json:"disabled"`
	Updated  int      `json:"updated"`
	Repos    int      `json:"repos"`   // git sources on after applying
	Sources  int      `json:"sources"` // managed sources on after applying
	Errors   []string `json:"errors,omitempty"`
}

// Changed: applying turned something on or changed a config (collect now).
func (a Applied) Changed() bool { return a.Created || a.Added+a.Enabled+a.Updated > 0 }

// Run is one collect → audit → upload of a workspace.
type Run struct {
	At             string          `json:"at"`
	OK             bool            `json:"ok"`
	CollectSeconds float64         `json:"collectSeconds"`
	CollectError   string          `json:"collectError,omitempty"`
	Upload         json.RawMessage `json:"upload,omitempty"` // fullsync.Last
	Error          string          `json:"error,omitempty"`
}

// WorkspaceReport is one target in a report. Run is nil when the workspace
// was not due (the server keeps the previous run).
type WorkspaceReport struct {
	ID          string  `json:"id"`
	WorkspaceID string  `json:"workspaceId"`
	Name        string  `json:"name"`
	Applied     Applied `json:"applied"`
	Run         *Run    `json:"run,omitempty"`
}

// Report is the body of POST /v1/collect/report.
type Report struct {
	At         string            `json:"at"`
	Repos      int               `json:"repos"` // folders in the inventory
	Error      string            `json:"error,omitempty"`
	Workspaces []WorkspaceReport `json:"workspaces"`
	// Stage, when set, is the whole report: one stage of a 지금 모으기 request (requests.go).
	Stage *StageReport `json:"stage,omitempty"`
}

// MaxBody is the body limit of the three paths (Witems nginx: 1m on /v1/collect/).
const MaxBody = 1 << 20

// Client calls the three paths with the link token (no cookie).
type Client struct {
	Config Config
	HTTP   *http.Client
}

func (c *Client) do(ctx context.Context, method, path string, in, out any) error {
	var body io.Reader
	if in != nil {
		raw, err := json.Marshal(in)
		if err != nil {
			return err
		}
		if len(raw) > MaxBody {
			return errors.New(i18n.T("srv.collector.body_too_big", path, len(raw)))
		}
		body = bytes.NewReader(raw)
	}
	ctx, cancel := context.WithTimeout(ctx, 60*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, method, c.Config.Target+path, body)
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+c.Config.Token)
	if in != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := c.httpClient().Do(req)
	if err != nil {
		return fmt.Errorf("%s %s: %w", method, path, err)
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 8<<20))
	if resp.StatusCode/100 != 2 {
		var e struct {
			Error struct{ Code, Message string } `json:"error"`
		}
		_ = json.Unmarshal(raw, &e)
		return fmt.Errorf("%s %s: %d %s %s", method, path, resp.StatusCode, e.Error.Code, e.Error.Message)
	}
	if out == nil {
		return nil
	}
	if err := json.Unmarshal(raw, out); err != nil {
		return fmt.Errorf("%s %s: %w", method, path, err)
	}
	return nil
}

// httpClient never follows a redirect (the token must not go to another address).
func (c *Client) httpClient() *http.Client {
	if c.HTTP != nil {
		return c.HTTP
	}
	return &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
}

// AddBranches fills each folder's newest branches (the Witems branch picker
// reads them) while the folder list stays within half the body limit; the
// folders past that go up without branches.
func AddBranches(ctx context.Context, repos []Repo) {
	budget := MaxBody / 2
	for _, r := range repos {
		raw, _ := json.Marshal(r)
		budget -= len(raw) + 1
	}
	for i := range repos {
		list := Branches(ctx, repos[i].Path, InventoryBranches)
		def := git.DefaultBranch(ctx, repos[i].Path)
		size := 16 + len(def) + 20
		for _, b := range list {
			size += len(b) + 3
		}
		if size > budget {
			return
		}
		budget -= size
		repos[i].Branches, repos[i].DefaultBranch = list, def
	}
}

// SendInventory posts the folder list.
func (c *Client) SendInventory(ctx context.Context, inv Inventory) error {
	return c.do(ctx, http.MethodPost, "/v1/collect/inventory", inv, nil)
}

// FetchTargets gets the plan.
func (c *Client) FetchTargets(ctx context.Context) (Targets, error) {
	var t Targets
	err := c.do(ctx, http.MethodGet, "/v1/collect/targets", nil, &t)
	return t, err
}

// SendReport posts what this run did.
func (c *Client) SendReport(ctx context.Context, r Report) error {
	return c.do(ctx, http.MethodPost, "/v1/collect/report", r, nil)
}

// Managed is collector-targets.json: which Mac workspaces follow the Witems
// plan (the standalone screen says so). No token, no paths.
type Managed struct {
	At         string          `json:"at"`
	Workspaces []ManagedTarget `json:"workspaces"`
}

// ManagedTarget is one Mac workspace that follows a plan workspace.
type ManagedTarget struct {
	WorkspaceID string `json:"workspaceId"`
	Name        string `json:"name"`
}

// ManagedPath is collector-targets.json of a data folder.
func ManagedPath(dataDir string) string { return filepath.Join(dataDir, "collector-targets.json") }

// SaveManaged writes collector-targets.json (0600).
func SaveManaged(dataDir string, m Managed) error {
	raw, err := json.MarshalIndent(m, "", "  ")
	if err != nil {
		return err
	}
	tmp := ManagedPath(dataDir) + ".tmp"
	if err := os.WriteFile(tmp, raw, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, ManagedPath(dataDir))
}

// ManagedFor is when the plan was last applied to a Mac workspace ("" when it does not follow one).
func ManagedFor(dataDir, wsID string) string {
	raw, err := os.ReadFile(ManagedPath(dataDir))
	if err != nil {
		return ""
	}
	var m Managed
	if json.Unmarshal(raw, &m) != nil {
		return ""
	}
	for _, w := range m.Workspaces {
		if w.WorkspaceID == wsID {
			return m.At
		}
	}
	return ""
}
