//go:build witems

package collector

// impact.go: 영향 분석 요청 (2026-12-09, 변경 영향 메뉴). A Witems copy has no
// git repository, so a branch or PR impact cannot run on the server. The
// owner asks on the Witems screen; the Mac gets the request with the
// 지금 모으기 requests (the same 5-minute GET), analyses with its real git
// in its own workspace, tells the stages and sends the stored run.
//
//	GET  /v1/collect/requests?impact=1        Mac ← {impact: [ImpactRequest]}
//	POST /v1/collect/impact/{id}/stage        Mac → {stage, error}: received | analyze | upload | failed
//	PUT  /v1/collect/impact/{id}/run          Mac → impact.Row (gzip): the server stores it and the request is done

import (
	"bytes"
	"compress/gzip"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"time"

	"github.com/forgen-team/atlas/internal/i18n"
)

// ImpactRequest is one pending 영향 분석 요청: the server copy id (the Mac
// workspace has the same id), its name and the impact input (kind diff or pr).
type ImpactRequest struct {
	ID          string          `json:"id"`
	WorkspaceID string          `json:"workspaceId"`
	Workspace   string          `json:"workspace"`
	Input       json.RawMessage `json:"input"`
	RequestedAt string          `json:"requestedAt"`
}

// StageFailed: the Mac could not analyse (Error says why); the request ends.
const StageFailed = "failed"

// ImpactStage is the body of POST /v1/collect/impact/{id}/stage.
type ImpactStage struct {
	Stage string `json:"stage"`
	Error string `json:"error,omitempty"`
}

// SendImpactStage tells one stage of an impact request.
func (c *Client) SendImpactStage(ctx context.Context, id string, s ImpactStage) error {
	return c.do(ctx, http.MethodPost, "/v1/collect/impact/"+id+"/stage", s, nil)
}

// SendImpactRun sends the stored run (impact.Row as JSON), gzipped: the
// compressed body stays under the 1MB of Witems nginx.
func (c *Client) SendImpactRun(ctx context.Context, id string, row any) error {
	raw, err := json.Marshal(row)
	if err != nil {
		return err
	}
	var buf bytes.Buffer
	zw := gzip.NewWriter(&buf)
	if _, err := zw.Write(raw); err != nil {
		return err
	}
	if err := zw.Close(); err != nil {
		return err
	}
	if buf.Len() > MaxBody {
		return errors.New(i18n.T("srv.collector.body_too_big", "/v1/collect/impact", buf.Len()))
	}
	ctx, cancel := context.WithTimeout(ctx, 60*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodPut, c.Config.Target+"/v1/collect/impact/"+id+"/run", &buf)
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+c.Config.Token)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Content-Encoding", "gzip")
	resp, err := c.httpClient().Do(req)
	if err != nil {
		return fmt.Errorf("PUT /v1/collect/impact: %w", err)
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 64<<10))
	if resp.StatusCode/100 != 2 {
		return fmt.Errorf("PUT /v1/collect/impact: %d %s", resp.StatusCode, bytes.TrimSpace(body))
	}
	return nil
}
