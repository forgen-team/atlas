package slack

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

// Rate limits (checked 2026-11 against docs.slack.dev):
//   - https://docs.slack.dev/changelog/2025/05/29/rate-limit-changes-for-non-marketplace-apps/
//     conversations.history and conversations.replies are Tier 1 (1 request per
//     minute, at most 15 messages per request) for commercially distributed apps
//     that are not in the Slack Marketplace and were created after 2025-05-29
//     (or newly installed). Internal customer-built apps keep Tier 3
//     (about 50+ requests per minute, up to 1000 messages per request).
//   - https://docs.slack.dev/apis/web-api/rate-limits/ — a 429 carries a
//     Retry-After header (seconds); only that method is blocked meanwhile.
//
// So the connector never assumes a page size: it asks for historyLimit and
// takes whatever Slack returns (has_more drives paging), and it waits out
// every 429 for the time Slack asks.

var (
	// apiBase is a variable so tests can point it at an httptest server.
	apiBase = "https://slack.com/api"
	// sleep waits d or until ctx ends; tests replace it to avoid real waits.
	sleep = func(ctx context.Context, d time.Duration) error {
		t := time.NewTimer(d)
		defer t.Stop()
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-t.C:
			return nil
		}
	}
)

const (
	maxRetries  = 5                // 429 retries per request
	maxWait     = 5 * time.Minute  // longest single Retry-After we honour
	defaultWait = 30 * time.Second // when a 429 has no usable Retry-After
	maxBody     = 8 << 20
)

// apiError is a Slack-level failure (HTTP 200 with ok:false).
type apiError struct{ Method, Code string }

func (e *apiError) Error() string { return "slack " + e.Method + ": " + e.Code }

type envelope struct {
	OK       bool   `json:"ok"`
	Error    string `json:"error"`
	Metadata struct {
		NextCursor string `json:"next_cursor"`
	} `json:"response_metadata"`
}

type client struct {
	http  *http.Client
	token string
}

// call performs a read-only GET of a Web API method and decodes the JSON
// body into out. The token only travels in the Authorization header and is
// never part of an error message.
func (c *client) call(ctx context.Context, method string, q url.Values, out any) (http.Header, error) {
	u := apiBase + "/" + method
	if len(q) > 0 {
		u += "?" + q.Encode()
	}
	for attempt := 0; ; attempt++ {
		resp, err := c.get(ctx, u)
		if err != nil {
			return nil, fmt.Errorf("slack %s: %w", method, err)
		}
		body, err := io.ReadAll(io.LimitReader(resp.Body, maxBody))
		_ = resp.Body.Close()
		if err != nil {
			return nil, fmt.Errorf("slack %s: read body: %w", method, err)
		}
		if resp.StatusCode == http.StatusTooManyRequests {
			if attempt >= maxRetries {
				return nil, fmt.Errorf("slack %s: still rate limited after %d retries", method, maxRetries)
			}
			if err := sleep(ctx, retryAfter(resp.Header)); err != nil {
				return nil, err
			}
			continue
		}
		if resp.StatusCode != http.StatusOK {
			return nil, fmt.Errorf("slack %s: HTTP %d", method, resp.StatusCode)
		}
		return resp.Header, decode(method, body, out)
	}
}

func (c *client) get(ctx context.Context, u string) (*http.Response, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return nil, errors.New("bad request")
	}
	req.Header.Set("Authorization", "Bearer "+c.token)
	resp, err := c.http.Do(req)
	if err != nil {
		// *url.Error repeats the URL (no secrets there) but keep only the cause.
		var ue *url.Error
		if errors.As(err, &ue) {
			return nil, ue.Err
		}
		return nil, err
	}
	return resp, nil
}

func decode(method string, body []byte, out any) error {
	var env envelope
	if err := json.Unmarshal(body, &env); err != nil {
		return fmt.Errorf("slack %s: bad JSON: %w", method, err)
	}
	if !env.OK {
		return &apiError{Method: method, Code: env.Error}
	}
	if err := json.Unmarshal(body, out); err != nil {
		return fmt.Errorf("slack %s: bad JSON: %w", method, err)
	}
	return nil
}

// retryAfter reads the Retry-After seconds, bounded to (0, maxWait].
func retryAfter(h http.Header) time.Duration {
	secs, err := strconv.Atoi(strings.TrimSpace(h.Get("Retry-After")))
	if err != nil || secs <= 0 {
		return defaultWait
	}
	return min(time.Duration(secs)*time.Second, maxWait)
}
