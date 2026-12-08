// Package atlassian is the HTTP client Jira and Confluence share (DESIGN
// §5.2): one Atlassian site, Basic auth with email + API token, read-only GETs,
// at most two requests in flight, and 429/503 retried after Retry-After (or an
// exponential backoff). The token only ever lives in the Authorization header:
// it is never put into an error, a log line or a URL.
package atlassian

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

// PageSize is the page size every list call asks for.
const PageSize = 100

const (
	maxInFlight   = 2
	maxRetries    = 5
	baseBackoff   = time.Second
	maxBackoff    = 60 * time.Second
	maxBodyBytes  = 64 << 20
	errSnippetLen = 200
)

// Client talks to one Atlassian site.
type Client struct {
	// Base is the site root, e.g. https://acme.atlassian.net.
	Base *url.URL
	// Sleep waits between retries; tests replace it.
	Sleep func(ctx context.Context, d time.Duration) error

	auth string
	http *http.Client
	sem  chan struct{}
}

// APIError is a non-2xx answer. It carries no credentials.
type APIError struct {
	Status int
	Path   string
	Detail string
}

func (e *APIError) Error() string {
	if e.Detail == "" {
		return fmt.Sprintf("atlassian: %s -> HTTP %d", e.Path, e.Status)
	}
	return fmt.Sprintf("atlassian: %s -> HTTP %d: %s", e.Path, e.Status, e.Detail)
}

// New builds a client. site is "acme.atlassian.net" or a full https URL;
// plain http is accepted for loopback hosts only (tests).
func New(site, email, token string) (*Client, error) {
	base, err := ParseSite(site)
	if err != nil {
		return nil, err
	}
	if email == "" || token == "" {
		return nil, errors.New("atlassian: email and API token are required")
	}
	return &Client{
		Base:  base,
		Sleep: sleep,
		auth:  "Basic " + base64.StdEncoding.EncodeToString([]byte(email+":"+token)),
		http:  &http.Client{Timeout: 60 * time.Second},
		sem:   make(chan struct{}, maxInFlight),
	}, nil
}

// ParseSite normalizes a site address into its root URL.
func ParseSite(site string) (*url.URL, error) {
	site = strings.TrimSpace(site)
	if site == "" {
		return nil, errors.New("atlassian: site is required")
	}
	if !strings.Contains(site, "://") {
		site = "https://" + site
	}
	u, err := url.Parse(site)
	if err != nil || u.Host == "" {
		return nil, fmt.Errorf("atlassian: invalid site %q", site)
	}
	if u.Scheme != "https" && !(u.Scheme == "http" && isLoopback(u.Hostname())) {
		return nil, fmt.Errorf("atlassian: site must use https (%s)", u.Host)
	}
	return &url.URL{Scheme: u.Scheme, Host: u.Host}, nil
}

func isLoopback(host string) bool {
	if host == "localhost" {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

// GetJSON GETs path (with query q) and decodes the JSON answer into out.
func (c *Client) GetJSON(ctx context.Context, path string, q url.Values, out any) error {
	body, _, err := c.Get(ctx, path, q)
	if err != nil {
		return err
	}
	if err := json.Unmarshal(body, out); err != nil {
		return fmt.Errorf("atlassian: %s: decode: %w", path, err)
	}
	return nil
}

// Get returns the body and headers of a successful GET.
func (c *Client) Get(ctx context.Context, path string, q url.Values) ([]byte, http.Header, error) {
	select {
	case c.sem <- struct{}{}:
		defer func() { <-c.sem }()
	case <-ctx.Done():
		return nil, nil, ctx.Err()
	}
	u := *c.Base
	u.Path = path
	u.RawQuery = q.Encode()
	for attempt := 0; ; attempt++ {
		body, hdr, status, err := c.do(ctx, u.String())
		if err != nil {
			return nil, nil, fmt.Errorf("atlassian: %s: %w", path, scrub(err))
		}
		if status >= 200 && status < 300 {
			return body, hdr, nil
		}
		apiErr := &APIError{Status: status, Path: path, Detail: snippet(body)}
		if (status != http.StatusTooManyRequests && status != http.StatusServiceUnavailable) || attempt >= maxRetries {
			return nil, nil, apiErr
		}
		if err := c.Sleep(ctx, retryDelay(hdr.Get("Retry-After"), attempt, time.Now())); err != nil {
			return nil, nil, err
		}
	}
}

func (c *Client) do(ctx context.Context, rawURL string) ([]byte, http.Header, int, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		return nil, nil, 0, err
	}
	req.Header.Set("Authorization", c.auth)
	req.Header.Set("Accept", "application/json")
	resp, err := c.http.Do(req)
	if err != nil {
		return nil, nil, 0, err
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxBodyBytes))
	return body, resp.Header, resp.StatusCode, err
}

// scrub drops the request URL net/http puts in transport errors (it may carry
// query text) and keeps the cause.
func scrub(err error) error {
	var ue *url.Error
	if errors.As(err, &ue) {
		return ue.Err
	}
	return err
}

func snippet(b []byte) string {
	s := strings.Join(strings.Fields(string(b)), " ")
	if len(s) > errSnippetLen {
		s = s[:errSnippetLen] + "…"
	}
	return s
}

// retryDelay honours Retry-After (seconds or an HTTP date) and otherwise
// backs off exponentially: 1s, 2s, 4s … capped at one minute.
func retryDelay(retryAfter string, attempt int, now time.Time) time.Duration {
	if retryAfter = strings.TrimSpace(retryAfter); retryAfter != "" {
		if secs, err := strconv.Atoi(retryAfter); err == nil && secs >= 0 {
			return min(time.Duration(secs)*time.Second, maxBackoff)
		}
		if t, err := http.ParseTime(retryAfter); err == nil {
			return min(max(t.Sub(now), 0), maxBackoff)
		}
	}
	return min(baseBackoff<<attempt, maxBackoff)
}

func sleep(ctx context.Context, d time.Duration) error {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-t.C:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

// Myself is the subset of /rest/api/3/myself the connectors use.
type Myself struct {
	AccountID    string `json:"accountId"`
	DisplayName  string `json:"displayName"`
	EmailAddress string `json:"emailAddress"`
	TimeZone     string `json:"timeZone"`
}

// Myself reads the calling user (also proves the credentials work).
func (c *Client) Myself(ctx context.Context) (Myself, error) {
	var me Myself
	err := c.GetJSON(ctx, "/rest/api/3/myself", nil, &me)
	return me, err
}
