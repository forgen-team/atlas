package github

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

const (
	// maxConcurrent is the number of requests in flight (DESIGN §5.2).
	maxConcurrent = 2
	// maxThrottleRetries bounds how often one request waits out a rate limit.
	maxThrottleRetries = 8
	// maxServerRetries bounds retries after a 5xx or a network error.
	maxServerRetries = 3
	maxBackoff       = time.Minute
	// maxRateWait is the longest wait for a rate limit reset; a longer one
	// fails the pull (the cursor keeps the last stored page).
	maxRateWait = 15 * time.Minute
	maxBody     = 32 << 20
	apiVersion  = "2022-11-28"
)

// apiError is a non-2xx answer. The text never contains the token: only the
// status, the request path and a short excerpt of the response body.
type apiError struct {
	Status int
	Path   string
	Body   string
}

func (e *apiError) Error() string {
	return fmt.Sprintf("github: %s: HTTP %d %s", e.Path, e.Status, e.Body)
}

// client is a read-only GitHub REST v3 client: Bearer token, at most
// maxConcurrent requests at once, and a shared pause after a rate limit
// (Retry-After, else X-RateLimit-Reset, else exponential backoff). It also
// pauses before the next request when X-RateLimit-Remaining reaches 0.
type client struct {
	base  *url.URL
	token string
	hc    *http.Client
	sem   chan struct{}
	sleep func(context.Context, time.Duration) error
	now   func() time.Time

	mu         sync.Mutex
	pauseUntil time.Time
	scopes     string // X-OAuth-Scopes of the latest answer (classic tokens only)

	requests, throttled atomic.Int64
}

func newClient(base *url.URL, token string) *client {
	return &client{
		base: base, token: token,
		hc: &http.Client{
			Timeout: 60 * time.Second,
			CheckRedirect: func(req *http.Request, via []*http.Request) error {
				if len(via) >= 3 {
					return errors.New("github: too many redirects")
				}
				if req.URL.Host != base.Host {
					return errors.New("github: refusing to follow a redirect to another host")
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

// getJSON requests path (relative to the API base), decodes the answer and
// reports whether the Link header has rel="next".
func (c *client) getJSON(ctx context.Context, path string, q url.Values, out any) (bool, error) {
	u := *c.base
	u.Path = strings.TrimRight(u.Path, "/") + path
	u.RawQuery = q.Encode()
	body, header, err := c.fetch(ctx, &u)
	if err != nil {
		return false, err
	}
	if err := json.Unmarshal(body, out); err != nil {
		return false, fmt.Errorf("github: %s: invalid JSON: %w", u.Path, err)
	}
	return hasNext(header.Get("Link")), nil
}

var linkNextRe = regexp.MustCompile(`<[^>]*>\s*;\s*rel="?next"?`)

// hasNext: the Link header names a next page. Only the presence is used; the
// next request is rebuilt from the page number, so a link to another host is
// never followed.
func hasNext(link string) bool { return linkNextRe.MatchString(link) }

// fetch performs the GET with throttling and retries and returns the body.
func (c *client) fetch(ctx context.Context, u *url.URL) ([]byte, http.Header, error) {
	throttles, failures := 0, 0
	for {
		if err := c.waitPause(ctx); err != nil {
			return nil, nil, err
		}
		status, header, body, err := c.once(ctx, u)
		switch {
		case err != nil:
			if ctx.Err() != nil {
				return nil, nil, ctx.Err()
			}
			failures++
			if failures > maxServerRetries {
				return nil, nil, fmt.Errorf("github: %s: %w", u.Path, err)
			}
			c.setPause(backoff(failures))
		case isRateLimited(status, header):
			c.throttled.Add(1)
			throttles++
			if throttles > maxThrottleRetries {
				return nil, nil, &apiError{Status: status, Path: u.Path, Body: "rate limited, giving up"}
			}
			wait := rateWait(header, c.now(), throttles)
			if wait > maxRateWait {
				return nil, nil, &apiError{Status: status, Path: u.Path,
					Body: "rate limit resets in " + wait.Round(time.Minute).String() + "; pull again later"}
			}
			log.Printf("github: rate limited on %s, waiting %s (retry %d/%d)", u.Path, wait, throttles, maxThrottleRetries)
			c.setPause(wait)
		case status >= 500 && failures < maxServerRetries:
			failures++
			c.setPause(backoff(failures))
		case status < 200 || status > 299:
			return nil, nil, &apiError{Status: status, Path: u.Path, Body: excerpt(body)}
		default:
			c.notePrimaryLimit(header)
			return body, header, nil
		}
	}
}

// isRateLimited: 429, or a 403 that GitHub marks as a rate limit (primary:
// X-RateLimit-Remaining 0; secondary: Retry-After).
func isRateLimited(status int, h http.Header) bool {
	if status == http.StatusTooManyRequests {
		return true
	}
	return status == http.StatusForbidden && (h.Get("Retry-After") != "" || h.Get("X-RateLimit-Remaining") == "0")
}

// notePrimaryLimit pauses until the reset when a successful answer used the
// last request of the window, so the next request does not hit the limit.
func (c *client) notePrimaryLimit(h http.Header) {
	if h.Get("X-RateLimit-Remaining") != "0" {
		return
	}
	if d := resetIn(h.Get("X-RateLimit-Reset"), c.now()); d > 0 {
		c.setPause(min(d, maxRateWait))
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
	req.Header.Set("Authorization", "Bearer "+c.token)
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("X-GitHub-Api-Version", apiVersion)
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

// sanitize drops the *url.Error wrapper's URL and keeps the cause.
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

// rateWait: Retry-After (seconds), else until X-RateLimit-Reset (epoch
// seconds, plus a second of slack), else exponential backoff.
func rateWait(h http.Header, now time.Time, attempt int) time.Duration {
	if secs, err := strconv.Atoi(strings.TrimSpace(h.Get("Retry-After"))); err == nil && secs >= 0 {
		return time.Duration(secs) * time.Second
	}
	if d := resetIn(h.Get("X-RateLimit-Reset"), now); d > 0 {
		return d
	}
	return backoff(attempt)
}

func resetIn(reset string, now time.Time) time.Duration {
	epoch, err := strconv.ParseInt(strings.TrimSpace(reset), 10, 64)
	if err != nil {
		return 0
	}
	return max(time.Unix(epoch, 0).Sub(now)+time.Second, 0)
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
