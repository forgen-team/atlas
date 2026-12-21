package llm

import (
	"bytes"
	"context"
	"io"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"time"
)

const maxResponseBytes = 32 << 20

// queueTimeoutWords: the gateway's 504 for a call that waited its whole queue
// time without a slot ("timed out waiting in interactive queue") — not a slow
// model, so it is waited out like a 429 queue_full.
var queueTimeoutWords = regexp.MustCompile(`timed out waiting in \w+ queue`)

func queuedOut(status int, body []byte) bool {
	return status == http.StatusGatewayTimeout && queueTimeoutWords.Match(body)
}

// maxBusyStep caps one backoff wait on a busy answer (without Retry-After).
const maxBusyStep = 8 * time.Second

// retryPolicy says how httpPost waits between attempts.
//   - 5xx: one more try after Delay.
//   - 429: the server is busy (e.g. the gateway queue is full), so it tries
//     again and again: after Retry-After when the answer has one, else after
//     Delay, 2·Delay, 4·Delay … up to maxBusyStep (so a slot that frees is
//     taken soon) — until the waits would pass MaxWait in all or the context
//     deadline.
//   - a usage limit ("weekly limit", in a 429 or 5xx body) is not retried.
type retryPolicy struct {
	Delay   time.Duration
	MaxWait time.Duration
}

// sleepFor waits between attempts; tests swap it to record the waits.
var sleepFor = sleepCtx

// httpPost posts body and retries 429 / 5xx as retryPolicy says. It returns
// the final status and body; mapping them to errors is the caller's job.
// Transport errors are returned as is (no retry).
func httpPost(ctx context.Context, client *http.Client, url string, headers map[string]string, body []byte, retry retryPolicy) (int, []byte, error) {
	start := time.Now()
	var waited time.Duration
	for attempt := 0; ; attempt++ {
		req, err := http.NewRequestWithContext(ctx, http.MethodPost, url, bytes.NewReader(body))
		if err != nil {
			return 0, nil, err
		}
		req.Header.Set("Content-Type", "application/json")
		for k, v := range headers {
			req.Header.Set(k, v)
		}
		status, hdr, out, err := doOnce(client, req)
		if err != nil {
			return 0, nil, err
		}
		busy := status
		if queuedOut(status, out) {
			busy = http.StatusTooManyRequests // no slot in time: as busy as a full queue
		}
		wait, again := retry.next(busy, hdr.Get("Retry-After"), attempt, waited, time.Now())
		if !again || (status >= http.StatusTooManyRequests && limitWords.Match(out)) {
			// a usage limit lasts until it resets: asking again now does not help
			return status, out, nil
		}
		// now is at least start+waited, also when tests make the waits instant.
		now := time.Now()
		if t := start.Add(waited); t.After(now) {
			now = t
		}
		if dl, ok := ctx.Deadline(); ok && now.Add(wait).After(dl) {
			return status, out, nil // the answer would come after the deadline anyway
		}
		if err := sleepFor(ctx, wait); err != nil {
			return status, out, err
		}
		waited += wait
	}
}

// next tells whether to try again after the attempt-th answer (from 0) and
// how long to wait first. waited is the time already spent waiting.
func (p retryPolicy) next(status int, retryAfter string, attempt int, waited time.Duration, now time.Time) (time.Duration, bool) {
	switch {
	case status == http.StatusTooManyRequests:
		wait := min(p.Delay<<min(attempt, 20), max(p.Delay, maxBusyStep))
		if d, ok := parseRetryAfter(retryAfter, now); ok {
			wait = max(d, p.Delay) // a Retry-After of 0 still waits, so MaxWait ends the tries
		}
		if waited+wait > p.MaxWait {
			return 0, false
		}
		return wait, true
	case status >= 500:
		return p.Delay, attempt == 0
	}
	return 0, false
}

// parseRetryAfter reads Retry-After as seconds or an HTTP date.
func parseRetryAfter(v string, now time.Time) (time.Duration, bool) {
	v = strings.TrimSpace(v)
	if v == "" {
		return 0, false
	}
	if secs, err := strconv.Atoi(v); err == nil && secs >= 0 {
		return time.Duration(secs) * time.Second, true
	}
	if t, err := http.ParseTime(v); err == nil {
		return max(t.Sub(now), 0), true
	}
	return 0, false
}

func doOnce(client *http.Client, req *http.Request) (int, http.Header, []byte, error) {
	resp, err := client.Do(req)
	if err != nil {
		return 0, nil, nil, err
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(io.LimitReader(resp.Body, maxResponseBytes))
	return resp.StatusCode, resp.Header, data, err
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

// trimBody shortens an error body for messages.
func trimBody(b []byte) string {
	const max = 300
	if len(b) > max {
		return string(b[:max]) + "…"
	}
	return string(bytes.TrimSpace(b))
}
