package bitbucket

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

const (
	// maxConcurrent is the number of requests in flight (DESIGN §5.2).
	maxConcurrent = 2
	// maxThrottleRetries bounds how often one request waits out a 429.
	maxThrottleRetries = 8
	// maxServerRetries bounds retries after a 5xx or a network error.
	maxServerRetries = 3
	maxBackoff       = time.Minute
	maxRetryAfter    = 10 * time.Minute
	maxBody          = 32 << 20
)

// apiError is a non-2xx answer. The text never contains credentials: only
// the status, the request path and a short excerpt of the response body.
type apiError struct {
	Status int
	Path   string
	Body   string
}

func (e *apiError) Error() string {
	return fmt.Sprintf("bitbucket: %s: HTTP %d %s", e.Path, e.Status, e.Body)
}

// client is a read-only Bitbucket Cloud REST 2.0 client: Basic auth, at most
// maxConcurrent requests at once, and a shared pause after a 429 (the
// Retry-After header, else exponential backoff).
type client struct {
	base        *url.URL
	user, token string
	hc          *http.Client
	sem         chan struct{}
	sleep       func(context.Context, time.Duration) error
	now         func() time.Time

	mu         sync.Mutex
	pauseUntil time.Time
	scopes     string // X-OAuth-Scopes of the latest answer

	requests, throttled atomic.Int64
}

func newClient(base *url.URL, user, token string) *client {
	return &client{
		base: base, user: user, token: token,
		hc: &http.Client{
			Timeout: 60 * time.Second,
			CheckRedirect: func(_ *http.Request, via []*http.Request) error {
				if len(via) >= 3 {
					return errors.New("bitbucket: too many redirects")
				}
				return nil
			},
		},
		sem:   make(chan struct{}, maxConcurrent),
		sleep: sleepCtx,
		now:   time.Now,
	}
}

func sleepCtx(ctx context.Context, d time.Duration) error {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-t.C:
		return nil
	}
}

// getJSON requests path (relative to the API base) and decodes the answer.
func (c *client) getJSON(ctx context.Context, path string, q url.Values, out any) error {
	u := *c.base
	u.Path = strings.TrimRight(u.Path, "/") + path
	u.RawQuery = q.Encode()
	return c.getURL(ctx, u.String(), out)
}

// getURL requests an absolute URL (a "next" link). Credentials are only ever
// sent to the API host the source was configured with.
func (c *client) getURL(ctx context.Context, rawURL string, out any) error {
	u, err := url.Parse(rawURL)
	if err != nil || u.Host != c.base.Host || u.Scheme != c.base.Scheme {
		return errors.New("bitbucket: refusing to follow a link to another host")
	}
	body, err := c.fetch(ctx, u)
	if err != nil {
		return err
	}
	if err := json.Unmarshal(body, out); err != nil {
		return fmt.Errorf("bitbucket: %s: invalid JSON: %w", u.Path, err)
	}
	return nil
}

// fetch performs the GET with throttling and retries and returns the body.
func (c *client) fetch(ctx context.Context, u *url.URL) ([]byte, error) {
	throttles, failures := 0, 0
	for {
		if err := c.waitPause(ctx); err != nil {
			return nil, err
		}
		status, header, body, err := c.once(ctx, u)
		switch {
		case err != nil:
			if ctx.Err() != nil {
				return nil, ctx.Err()
			}
			failures++
			if failures > maxServerRetries {
				return nil, fmt.Errorf("bitbucket: %s: %w", u.Path, err)
			}
			c.setPause(backoff(failures))
		case status == http.StatusTooManyRequests:
			c.throttled.Add(1)
			throttles++
			if throttles > maxThrottleRetries {
				return nil, &apiError{Status: status, Path: u.Path, Body: "rate limited, giving up"}
			}
			wait := retryAfter(header.Get("Retry-After"), c.now(), throttles)
			log.Printf("bitbucket: 429 on %s, waiting %s (retry %d/%d)", u.Path, wait, throttles, maxThrottleRetries)
			c.setPause(wait)
		case status >= 500 && failures < maxServerRetries:
			failures++
			c.setPause(backoff(failures))
		case status < 200 || status > 299:
			return nil, &apiError{Status: status, Path: u.Path, Body: excerpt(body)}
		default:
			return body, nil
		}
	}
}

// once sends one request while holding a concurrency slot.
func (c *client) once(ctx context.Context, u *url.URL) (int, http.Header, []byte, error) {
	select {
	case c.sem <- struct{}{}:
	case <-ctx.Done():
		return 0, nil, nil, ctx.Err()
	}
	defer func() { <-c.sem }()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u.String(), nil)
	if err != nil {
		return 0, nil, nil, err
	}
	req.SetBasicAuth(c.user, c.token)
	req.Header.Set("Accept", "application/json")
	req.Header.Set("User-Agent", "atlas-connector")
	c.requests.Add(1)
	resp, err := c.hc.Do(req)
	if err != nil {
		return 0, nil, nil, sanitize(err)
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxBody))
	if err != nil {
		return 0, nil, nil, err
	}
	if s := resp.Header.Get("X-OAuth-Scopes"); s != "" {
		c.mu.Lock()
		c.scopes = s
		c.mu.Unlock()
	}
	return resp.StatusCode, resp.Header, body, nil
}

// sanitize drops the *url.Error wrapper's URL (it has no credentials, but the
// query is noise) and keeps the cause.
func sanitize(err error) error {
	var ue *url.Error
	if errors.As(err, &ue) {
		return ue.Err
	}
	return err
}

func (c *client) waitPause(ctx context.Context) error {
	c.mu.Lock()
	d := c.pauseUntil.Sub(c.now())
	c.mu.Unlock()
	if d <= 0 {
		return nil
	}
	return c.sleep(ctx, d)
}

// setPause makes every request wait at least d from now.
func (c *client) setPause(d time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if until := c.now().Add(d); until.After(c.pauseUntil) {
		c.pauseUntil = until
	}
}

func (c *client) grantedScopes() string {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.scopes
}

// retryAfter reads the header (seconds or an HTTP date); without it the wait
// grows exponentially with the attempt number.
func retryAfter(h string, now time.Time, attempt int) time.Duration {
	h = strings.TrimSpace(h)
	if secs, err := strconv.Atoi(h); err == nil && secs >= 0 {
		return min(time.Duration(secs)*time.Second, maxRetryAfter)
	}
	if t, err := http.ParseTime(h); err == nil {
		return min(max(t.Sub(now), 0), maxRetryAfter)
	}
	return backoff(attempt)
}

func backoff(attempt int) time.Duration {
	return min(time.Second<<min(max(attempt-1, 0), 6), maxBackoff)
}

func excerpt(b []byte) string {
	s := strings.Join(strings.Fields(string(b)), " ")
	if len(s) > 200 {
		s = s[:200] + "…"
	}
	return s
}
