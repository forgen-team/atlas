// Package slack is the read-only Slack connector (design §5.2, S13, D5): a
// user token (xoxp) reads only the channels the user picked. It calls
// auth.test, conversations.info, conversations.history, conversations.replies
// and users.info — never a write method.
package slack

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"time"

	"github.com/forgen-team/atlas/internal/connector"
)

// Kind is the sources.kind this package registers.
const Kind = "slack"

func init() { connector.Register(Kind, newConnector) }

// Limits that bound a run (design §5.2: channel / period caps).
const (
	maxChannels         = 50
	defaultMaxMessages  = 2000
	hardMaxMessages     = 20000
	defaultLookbackDays = 14  // threads and edits this recent are re-checked each run
	defaultSinceDays    = 730 // D13: 24 months
	historyLimit        = 200 // Slack lowers this to 15 for non-Marketplace apps (api.go)
)

type config struct {
	Channels           []string `json:"channels"` // channel ids (C… public, G… private)
	Since              string   `json:"since,omitempty"`
	MaxMessagesPerRun  int      `json:"maxMessagesPerRun,omitempty"`
	ThreadLookbackDays int      `json:"threadLookbackDays,omitempty"`
}

var channelID = regexp.MustCompile(`^[CG][A-Z0-9]{6,}$`)

type conn struct {
	api      *client
	channels []string
	since    string // fixed lower bound (ts), used when a channel has no cursor yet
	maxMsgs  int
	lookback int64 // microseconds
	users    map[string]string
	names    map[string]string
	teamURL  string
}

func newConnector(src connector.Source, secret string) (connector.Connector, error) {
	var cfg config
	if err := json.Unmarshal(src.Config, &cfg); err != nil {
		return nil, fmt.Errorf("slack: config: %w", err)
	}
	if secret == "" {
		return nil, errors.New("slack: no token")
	}
	if len(cfg.Channels) == 0 || len(cfg.Channels) > maxChannels {
		return nil, fmt.Errorf("slack: pick 1..%d channels (got %d)", maxChannels, len(cfg.Channels))
	}
	for _, ch := range cfg.Channels {
		if !channelID.MatchString(ch) {
			return nil, fmt.Errorf("slack: %q is not a channel id (C… or G…)", ch)
		}
	}
	since, err := sinceTs(cfg.Since, time.Now())
	if err != nil {
		return nil, err
	}
	maxMsgs := cfg.MaxMessagesPerRun
	if maxMsgs <= 0 {
		maxMsgs = defaultMaxMessages
	}
	days := cfg.ThreadLookbackDays
	if days <= 0 {
		days = defaultLookbackDays
	}
	return &conn{
		api:      &client{http: &http.Client{Timeout: 30 * time.Second}, token: secret},
		channels: cfg.Channels,
		since:    since,
		maxMsgs:  min(maxMsgs, hardMaxMessages),
		lookback: int64(days) * 24 * int64(time.Hour/time.Microsecond),
		users:    map[string]string{},
		names:    map[string]string{},
	}, nil
}

// sinceTs turns config.since (RFC 3339 or YYYY-MM-DD) into a ts; the default
// is 24 months back.
func sinceTs(s string, now time.Time) (string, error) {
	if s == "" {
		return microTs(now.AddDate(0, 0, -defaultSinceDays).UnixMicro()), nil
	}
	for _, layout := range []string{time.RFC3339, "2006-01-02"} {
		if t, err := time.Parse(layout, s); err == nil {
			return microTs(t.UnixMicro()), nil
		}
	}
	return "", fmt.Errorf("slack: since %q is neither RFC 3339 nor YYYY-MM-DD", s)
}

type authInfo struct {
	URL    string `json:"url"`
	Team   string `json:"team"`
	User   string `json:"user"`
	UserID string `json:"user_id"`
}

func (c *conn) authTest(ctx context.Context) (authInfo, http.Header, error) {
	var out authInfo
	h, err := c.api.call(ctx, "auth.test", nil, &out)
	return out, h, err
}

// isWriteScope flags scopes this read-only tool does not need (design §8.1).
func isWriteScope(s string) bool {
	return strings.Contains(s, ":write") || strings.Contains(s, ":manage") || s == "admin" || strings.HasPrefix(s, "admin.")
}

// Test checks the token (auth.test) and that every picked channel is
// reachable, and warns when the token can write.
func (c *conn) Test(ctx context.Context) (connector.Scope, error) {
	info, h, err := c.authTest(ctx)
	if err != nil {
		return connector.Scope{}, err
	}
	sc := connector.Scope{Account: info.User + "@" + info.Team}
	for _, s := range strings.Split(h.Get("X-OAuth-Scopes"), ",") {
		if s = strings.TrimSpace(s); s != "" {
			sc.Granted = append(sc.Granted, s)
			if isWriteScope(s) {
				sc.Warnings = append(sc.Warnings, "쓰기 권한이 있는 범위("+s+")가 토큰에 있습니다. 읽기 범위만 가진 토큰을 쓰세요.")
			}
		}
	}
	for _, ch := range c.channels {
		var apiErr *apiError
		_, err := c.channelName(ctx, ch)
		switch {
		case err == nil:
			sc.Items++
		case errors.As(err, &apiErr):
			sc.Warnings = append(sc.Warnings, "채널 "+ch+" 접근 불가: "+apiErr.Code)
		default:
			return sc, err
		}
	}
	if sc.Items == 0 {
		return sc, errors.New("slack: none of the picked channels is accessible")
	}
	return sc, nil
}

func (c *conn) channelName(ctx context.Context, ch string) (string, error) {
	if n, ok := c.names[ch]; ok {
		return n, nil
	}
	var out struct {
		Channel struct {
			Name string `json:"name"`
		} `json:"channel"`
	}
	if _, err := c.api.call(ctx, "conversations.info", url.Values{"channel": {ch}}, &out); err != nil {
		return "", err
	}
	c.names[ch] = out.Channel.Name
	return out.Channel.Name, nil
}

// userName resolves a user id to a display name (cached per connector). A
// Slack-level failure (user_not_found, missing_scope) falls back to the id;
// transport errors and rate-limit exhaustion are returned.
func (c *conn) userName(ctx context.Context, id string) (string, error) {
	if n, ok := c.users[id]; ok {
		return n, nil
	}
	var out struct {
		User struct {
			Name     string `json:"name"`
			RealName string `json:"real_name"`
			Profile  struct {
				DisplayName string `json:"display_name"`
				RealName    string `json:"real_name"`
			} `json:"profile"`
		} `json:"user"`
	}
	_, err := c.api.call(ctx, "users.info", url.Values{"user": {id}}, &out)
	var apiErr *apiError
	if errors.As(err, &apiErr) {
		log.Printf("slack: user %s not resolved (%s); using the id", id, apiErr.Code)
		c.users[id] = id
		return id, nil
	}
	if err != nil {
		return "", err
	}
	name := firstNonEmpty(out.User.Profile.DisplayName, out.User.Profile.RealName, out.User.RealName, out.User.Name, id)
	c.users[id] = name
	return name, nil
}

func firstNonEmpty(xs ...string) string {
	for _, x := range xs {
		if x != "" {
			return x
		}
	}
	return ""
}
