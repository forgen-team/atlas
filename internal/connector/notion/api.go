package notion

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Limits (checked 2026-11 against https://developers.notion.com/reference/request-limits):
//   - per connection (integration) a fixed budget per 60 s window: 180 requests
//     (average 3/s) on every plan except Business/Enterprise (600, average 10/s);
//     it may be spent in a burst. Querying a data source has its own limit of
//     about 3 requests per second.
//   - an over-limit request gets HTTP 429 with an integer Retry-After (at most
//     60 s); 529 ("service_overload") is retried the same way.
//   - lists take page_size 1..100 and a start_cursor.
// We stay at the lowest plan's 3 requests per second with a token bucket and
// honour Retry-After on 429/529 (exponential backoff when it is missing).

const apiVersion = "2026-03-11"

var (
	// apiBase is a variable so tests can point it at an httptest server.
	apiBase = "https://api.notion.com/v1"
	// requestsPerSecond is the token bucket refill rate (tests raise it).
	requestsPerSecond = 3.0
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
	maxRetries = 5
	maxWait    = 60 * time.Second
	maxBody    = 16 << 20
)

// apiError is a Notion error response (the code, never the message body).
type apiError struct {
	Path   string
	Status int
	Code   string
}

func (e *apiError) Error() string {
	return fmt.Sprintf("notion %s: HTTP %d %s", e.Path, e.Status, e.Code)
}

// notReachable reports a 403/404: the integration cannot see that object.
func notReachable(err error) bool {
	var ae *apiError
	return errors.As(err, &ae) && (ae.Status == http.StatusNotFound || ae.Status == http.StatusForbidden)
}

// bucket is a token bucket: rate tokens per second, burst of rate.
type bucket struct {
	mu     sync.Mutex
	tokens float64
	last   time.Time
	rate   float64
}

func newBucket(rate float64) *bucket {
	return &bucket{tokens: rate, last: time.Now(), rate: rate}
}

func (b *bucket) wait(ctx context.Context) error {
	for {
		b.mu.Lock()
		now := time.Now()
		b.tokens = math.Min(b.rate, b.tokens+now.Sub(b.last).Seconds()*b.rate)
		b.last = now
		if b.tokens >= 1 {
			b.tokens--
			b.mu.Unlock()
			return nil
		}
		need := time.Duration((1 - b.tokens) / b.rate * float64(time.Second))
		b.mu.Unlock()
		if err := sleep(ctx, need); err != nil {
			return err
		}
	}
}

type client struct {
	http   *http.Client
	token  string
	bucket *bucket
}

// do sends one request (GET, or POST with a JSON body) and decodes the JSON
// answer into out. The token only travels in the Authorization header.
func (c *client) do(ctx context.Context, method, path string, q url.Values, body, out any) error {
	var payload []byte
	if body != nil {
		var err error
		if payload, err = json.Marshal(body); err != nil {
			return err
		}
	}
	u := apiBase + path
	if len(q) > 0 {
		u += "?" + q.Encode()
	}
	for attempt := 0; ; attempt++ {
		if err := c.bucket.wait(ctx); err != nil {
			return err
		}
		status, header, data, err := c.send(ctx, method, u, payload)
		if err != nil {
			return fmt.Errorf("notion %s: %w", path, err)
		}
		if status == http.StatusTooManyRequests || status == 529 {
			if attempt >= maxRetries {
				return fmt.Errorf("notion %s: still rate limited after %d retries", path, maxRetries)
			}
			if err := sleep(ctx, retryAfter(header, attempt)); err != nil {
				return err
			}
			continue
		}
		if status != http.StatusOK {
			var e struct {
				Code string `json:"code"`
			}
			_ = json.Unmarshal(data, &e) // a non-JSON error body just leaves the code empty
			return &apiError{Path: path, Status: status, Code: e.Code}
		}
		if err := json.Unmarshal(data, out); err != nil {
			return fmt.Errorf("notion %s: bad JSON: %w", path, err)
		}
		return nil
	}
}

func (c *client) send(ctx context.Context, method, u string, payload []byte) (int, http.Header, []byte, error) {
	req, err := http.NewRequestWithContext(ctx, method, u, bytes.NewReader(payload))
	if err != nil {
		return 0, nil, nil, errors.New("bad request")
	}
	req.Header.Set("Authorization", "Bearer "+c.token)
	req.Header.Set("Notion-Version", apiVersion)
	if payload != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := c.http.Do(req)
	if err != nil {
		var ue *url.Error
		if errors.As(err, &ue) {
			return 0, nil, nil, ue.Err // drop the URL, keep the cause
		}
		return 0, nil, nil, err
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(io.LimitReader(resp.Body, maxBody))
	return resp.StatusCode, resp.Header, data, err
}

// retryAfter reads Retry-After (seconds, capped at 60) or backs off 1, 2, 4 …
func retryAfter(h http.Header, attempt int) time.Duration {
	if secs, err := strconv.Atoi(strings.TrimSpace(h.Get("Retry-After"))); err == nil && secs > 0 {
		return min(time.Duration(secs)*time.Second, maxWait)
	}
	return min(time.Duration(1<<attempt)*time.Second, maxWait)
}
