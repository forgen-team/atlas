//go:build punisher

package export

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"
)

// errRemoteMissing: punisher has no card with that external id (the user deleted it there).
var errRemoteMissing = errors.New("punisher 에 그 카드가 없습니다")

// client is the HTTP client of punisher calls (server to server, no cookies).
var client = &http.Client{Timeout: 15 * time.Second}

// remoteCard is the part of punisher's card response atlas keeps.
type remoteCard struct {
	ID    string `json:"id"`
	Stale bool   `json:"stale"`
}

// postCard creates or updates (same externalId) the punisher card:
// POST {url}/v1/cards {sourceKind:"external", externalId, sourceUrl, front, back, stale:false}.
func postCard(ctx context.Context, t Target, o Out) (remoteCard, error) {
	body := map[string]any{"sourceKind": "external", "externalId": o.ExternalID, "sourceUrl": o.SourceURL,
		"front": o.Front, "back": o.Back, "stale": false}
	return call(ctx, t, http.MethodPost, "/v1/cards", body)
}

// patchStale sets or clears "evidence changed" on the punisher card:
// PATCH {url}/v1/cards/external/{externalId} {stale}.
func patchStale(ctx context.Context, t Target, externalID string, stale bool) (remoteCard, error) {
	return call(ctx, t, http.MethodPatch, "/v1/cards/external/"+url.PathEscape(externalID), map[string]any{"stale": stale})
}

func call(ctx context.Context, t Target, method, path string, body any) (remoteCard, error) {
	raw, err := json.Marshal(body)
	if err != nil {
		return remoteCard{}, err
	}
	req, err := http.NewRequestWithContext(ctx, method, strings.TrimRight(t.URL, "/")+path, bytes.NewReader(raw))
	if err != nil {
		return remoteCard{}, fmt.Errorf("punisher 주소: %w", err)
	}
	req.Header.Set("Content-Type", "application/json")
	if t.Token != "" {
		req.Header.Set("X-Internal-Token", t.Token)
		req.Header.Set("X-Internal-User-Id", t.UserID)
	}
	resp, err := client.Do(req)
	if err != nil {
		return remoteCard{}, fmt.Errorf("punisher %s %s: %w", method, path, err)
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return remoteCard{}, fmt.Errorf("punisher %s %s: read: %w", method, path, err)
	}
	if resp.StatusCode == http.StatusNotFound && method == http.MethodPatch {
		return remoteCard{}, errRemoteMissing
	}
	if resp.StatusCode/100 != 2 {
		return remoteCard{}, fmt.Errorf("punisher %s %s: %d %s", method, path, resp.StatusCode, strings.TrimSpace(string(data[:min(len(data), 300)])))
	}
	var rc remoteCard
	if err := json.Unmarshal(data, &rc); err != nil || rc.ID == "" {
		return remoteCard{}, fmt.Errorf("punisher %s %s: unexpected response %q", method, path, string(data[:min(len(data), 200)]))
	}
	return rc, nil
}
