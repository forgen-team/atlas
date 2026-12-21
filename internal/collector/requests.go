//go:build witems

package collector

// requests.go: 지금 모으기 (2026-11-30). The owner presses [지금 모으기] on
// the Witems screen; the server keeps one request per plan workspace. The
// Mac's job wakes every 5 minutes and only asks for the requests (one small
// GET); when there is one it runs that workspace now, past the daily rule,
// and tells each stage on the report path. The final stage removes the request.
//
//	GET  /v1/collect/requests  Mac ← the pending requests
//	POST /v1/collect/report    Mac → {stage: StageReport} (no workspaces): one stage of one request

import (
	"context"
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"time"
)

// Request is one pending 지금 모으기 of a plan workspace.
type Request struct {
	ID          string `json:"id"`
	PlanID      string `json:"planId"`
	WorkspaceID string `json:"workspaceId,omitempty"`
	Name        string `json:"name"`
	RequestedAt string `json:"requestedAt"`
}

// Requests is GET /v1/collect/requests. Impact are the 영향 분석 요청
// (impact.go) — only a Mac that asks with ?impact=1 gets them.
type Requests struct {
	Requests []Request       `json:"requests"`
	Impact   []ImpactRequest `json:"impact,omitempty"`
}

// StageReport is one stage of one request (Report.Stage).
type StageReport struct {
	RequestID string `json:"requestId"`
	Stage     string `json:"stage"`
	Run       *Run   `json:"run,omitempty"`
	Error     string `json:"error,omitempty"` // done without a run: why (paused, not in the plan)
}

// FetchRequests gets the pending requests.
func (c *Client) FetchRequests(ctx context.Context) (Requests, error) {
	var r Requests
	err := c.do(ctx, http.MethodGet, "/v1/collect/requests?impact=1", nil, &r)
	return r, err
}

// SendStage tells one stage of a request.
func (c *Client) SendStage(ctx context.Context, at string, s StageReport) error {
	return c.do(ctx, http.MethodPost, "/v1/collect/report", Report{At: at, Workspaces: []WorkspaceReport{}, Stage: &s}, nil)
}

// FullEvery is how often the 5-minute job does the rest of a targets run
// (folder list, plan, apply, the daily rule) when nothing was requested —
// the hourly wake it had before.
const FullEvery = time.Hour

// TickPath is collector-tick.json: when the job last did a full targets run.
func TickPath(dataDir string) string { return filepath.Join(dataDir, "collector-tick.json") }

// TickDue: no full run yet, or the last one is FullEvery old (a minute early
// is fine: launchd's 5-minute wakes drift).
func TickDue(dataDir string, now time.Time) bool {
	var t struct{ At time.Time }
	raw, err := os.ReadFile(TickPath(dataDir))
	if err != nil || json.Unmarshal(raw, &t) != nil {
		return true
	}
	return now.Sub(t.At) >= FullEvery-time.Minute || now.Before(t.At)
}

// SaveTick records a full run.
func SaveTick(dataDir string, now time.Time) error {
	raw, _ := json.Marshal(struct{ At time.Time }{now.UTC()})
	return os.WriteFile(TickPath(dataDir), raw, 0o600)
}
