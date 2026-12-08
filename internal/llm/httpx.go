package llm

import (
	"bytes"
	"context"
	"io"
	"net/http"
	"time"
)

const maxResponseBytes = 32 << 20

// httpPost posts body once and, on 429 or 5xx, once more after retryDelay.
// It returns the final status and body; mapping them to errors is the
// caller's job. Transport errors are returned as is (no retry).
func httpPost(ctx context.Context, client *http.Client, url string, headers map[string]string, body []byte, retryDelay time.Duration) (int, []byte, error) {
	var status int
	var out []byte
	for attempt := 0; attempt < 2; attempt++ {
		req, err := http.NewRequestWithContext(ctx, http.MethodPost, url, bytes.NewReader(body))
		if err != nil {
			return 0, nil, err
		}
		req.Header.Set("Content-Type", "application/json")
		for k, v := range headers {
			req.Header.Set(k, v)
		}
		status, out, err = doOnce(client, req)
		if err != nil {
			return 0, nil, err
		}
		if status != http.StatusTooManyRequests && status < 500 {
			break
		}
		if attempt == 0 {
			if err := sleepCtx(ctx, retryDelay); err != nil {
				return status, out, err
			}
		}
	}
	return status, out, nil
}

func doOnce(client *http.Client, req *http.Request) (int, []byte, error) {
	resp, err := client.Do(req)
	if err != nil {
		return 0, nil, err
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(io.LimitReader(resp.Body, maxResponseBytes))
	return resp.StatusCode, data, err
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
