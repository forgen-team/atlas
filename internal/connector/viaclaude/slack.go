package viaclaude

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/forgen-team/atlas/internal/connector"
	"github.com/forgen-team/atlas/internal/llm"
)

// slack-claude: the Slack channels the owner picked, read through the
// claude.ai Slack connector (slack_read_channel, slack_read_thread). Items
// match the token connector (internal/connector/slack): kind slack_msg,
// external id "C…:ts", thread replies point at "C…:thread_ts".

func init() { connector.Register(KindSlack, newSlack) }

const (
	toolSlackReadChannel = "mcp__claude_ai_Slack__slack_read_channel"
	toolSlackReadThread  = "mcp__claude_ai_Slack__slack_read_thread"

	slackMaxChannels       = 50
	slackDefaultMaxMsgs    = 500
	slackHardMaxMsgs       = 5000
	slackDefaultSinceDays  = 180 // owner, 2026-11-26: last 6 months
	slackDefaultLookback   = 7   // days of threads re-checked each run
	slackPageLimit         = 100
	slackThreadLimit       = 200
	slackMaxThreadPages    = 200 // pages may shrink to a few messages
	slackFallbackWorkspace = "https://slack.com/"
)

type slackConfig struct {
	Channels           []string `json:"channels"`
	Since              string   `json:"since,omitempty"`
	MaxMessagesPerRun  int      `json:"maxMessagesPerRun,omitempty"`
	ThreadLookbackDays int      `json:"threadLookbackDays,omitempty"`
	WorkspaceURL       string   `json:"workspaceUrl,omitempty"` // https://<team>.slack.com/ for message links
}

var slackChannelID = regexp.MustCompile(`^[CG][A-Z0-9]{6,}$`)

// isPrivateConversation: DMs (D…) and group DMs are never collected, whatever
// the config says. A group DM can carry a G… id; Slack names it "mpdm-…".
func isPrivateConversation(id, name string) bool {
	name = strings.TrimPrefix(strings.TrimSpace(name), "#")
	return strings.HasPrefix(id, "D") || strings.HasPrefix(name, "mpdm-")
}

type slackConn struct {
	caller   Caller
	channels []string
	since    string // ts lower bound for a channel with no cursor yet
	maxMsgs  int
	lookback int64 // microseconds
	teamURL  string
}

func newSlack(src connector.Source, _ string) (connector.Connector, error) {
	var cfg slackConfig
	if err := json.Unmarshal(src.Config, &cfg); err != nil {
		return nil, fmt.Errorf("slack-claude: config: %w", err)
	}
	if len(cfg.Channels) == 0 || len(cfg.Channels) > slackMaxChannels {
		return nil, fmt.Errorf("slack-claude: pick 1..%d channels (got %d)", slackMaxChannels, len(cfg.Channels))
	}
	for _, ch := range cfg.Channels {
		if !slackChannelID.MatchString(ch) {
			return nil, fmt.Errorf("slack-claude: %q is not a channel id (C… or G…)", ch)
		}
	}
	since, err := slackSince(cfg.Since, time.Now())
	if err != nil {
		return nil, err
	}
	maxMsgs := cfg.MaxMessagesPerRun
	if maxMsgs <= 0 {
		maxMsgs = slackDefaultMaxMsgs
	}
	days := cfg.ThreadLookbackDays
	if days <= 0 {
		days = slackDefaultLookback
	}
	team := strings.TrimSpace(cfg.WorkspaceURL)
	if team != "" {
		if !strings.HasPrefix(team, "https://") {
			return nil, fmt.Errorf("slack-claude: workspaceUrl %q must start with https://", team)
		}
		team = strings.TrimRight(team, "/") + "/"
	}
	return &slackConn{
		caller:   newCaller(),
		channels: cfg.Channels,
		since:    since,
		maxMsgs:  min(maxMsgs, slackHardMaxMsgs),
		lookback: int64(days) * 24 * int64(time.Hour/time.Microsecond),
		teamURL:  team,
	}, nil
}

// slackSince turns config.since (RFC 3339 or YYYY-MM-DD) into a ts; the
// default is 90 days back.
func slackSince(s string, now time.Time) (string, error) {
	if s == "" {
		return slackMicroTs(now.AddDate(0, 0, -slackDefaultSinceDays).UnixMicro()), nil
	}
	for _, layout := range []string{time.RFC3339, "2006-01-02"} {
		if t, err := time.Parse(layout, s); err == nil {
			return slackMicroTs(t.UnixMicro()), nil
		}
	}
	return "", fmt.Errorf("slack-claude: since %q is neither RFC 3339 nor YYYY-MM-DD", s)
}

// Test reads one message of every picked channel: that is exactly the
// access Pull needs.
func (c *slackConn) Test(ctx context.Context) (connector.Scope, error) {
	sc := connector.Scope{Account: "claude.ai Slack 커넥터(Claude 로그인)"}
	sc.Warnings = append(sc.Warnings, "메시지 내용이 Claude(Anthropic)를 거쳐 수집됩니다.")
	for _, ch := range c.channels {
		parts, err := call(ctx, c.caller, toolSlackReadChannel, map[string]any{"channel_id": ch, "limit": 1})
		if err != nil {
			if ctx.Err() != nil {
				return sc, err
			}
			sc.Warnings = append(sc.Warnings, "채널 "+ch+" 접근 불가: "+err.Error())
			continue
		}
		pg := parseSlack(parts)
		if pg.ChannelName == "" && len(pg.Messages) == 0 {
			body, _ := slackUnwrap(parts)
			sc.Warnings = append(sc.Warnings, "채널 "+ch+" 결과를 읽지 못했습니다: "+viaTrunc(body, 120))
			continue
		}
		sc.Items++
	}
	if sc.Items == 0 {
		return sc, errors.New("slack-claude: none of the picked channels is readable through Claude")
	}
	return sc, nil
}

// slackState is the cursor (JSON). One Pull reads one slack_read_channel
// page of one channel plus the changed threads on it.
type slackState struct {
	Since   string                `json:"since"`
	I       int                   `json:"i"` // channel being scanned
	N       int                   `json:"n"` // items emitted in this run
	Ch      map[string]*slackChan `json:"ch"`
	Threads map[string]int        `json:"threads"`        // "C1:ts" -> reply count already collected
	Team    string                `json:"team,omitempty"` // workspace URL learned from message links
	PS      int                   `json:"ps,omitempty"`   // channel page size after a too-large result
	TPS     int                   `json:"tps,omitempty"`  // thread page size after a too-large result
}

type slackChan struct {
	Last   string `json:"last"`             // newest ts of the last finished scan
	High   string `json:"high,omitempty"`   // newest ts of the scan in progress
	Oldest string `json:"oldest,omitempty"` // lower bound of the scan in progress
	Cursor string `json:"cursor,omitempty"` // tool cursor of the next page
	Name   string `json:"name,omitempty"`
}

func (c *slackConn) loadState(cursor string) (*slackState, error) {
	st := &slackState{Since: c.since}
	if cursor != "" {
		if err := json.Unmarshal([]byte(cursor), st); err != nil {
			return nil, fmt.Errorf("slack-claude: bad cursor: %w", err)
		}
	}
	if st.Ch == nil {
		st.Ch = map[string]*slackChan{}
	}
	if st.Threads == nil {
		st.Threads = map[string]int{}
	}
	return st, nil
}

// Pull reads one page of the channel in progress.
func (c *slackConn) Pull(ctx context.Context, cursor string) (connector.Batch, string, error) {
	st, err := c.loadState(cursor)
	if err != nil {
		return connector.Batch{}, "", err
	}
	if st.I >= len(c.channels) {
		st.I, st.N = 0, 0
	}
	ch := c.channels[st.I]
	cs := st.Ch[ch]
	if cs == nil {
		cs = &slackChan{Last: st.Since}
		st.Ch[ch] = cs
	}
	items, err := c.scanPage(ctx, st, ch, cs)
	if err != nil {
		return connector.Batch{}, "", err
	}
	st.N += len(items)
	done := st.I >= len(c.channels)
	if done || st.N >= c.maxMsgs {
		done, st.N = true, 0
		if st.I >= len(c.channels) {
			st.I = 0
		}
	}
	next, err := json.Marshal(st)
	if err != nil {
		return connector.Batch{}, "", err
	}
	return connector.Batch{Items: items, Done: done}, string(next), nil
}

func (c *slackConn) scanPage(ctx context.Context, st *slackState, ch string, cs *slackChan) ([]connector.Item, error) {
	if cs.Cursor == "" {
		last, err := slackTsMicro(cs.Last)
		if err != nil {
			return nil, err
		}
		since, err := slackTsMicro(st.Since)
		if err != nil {
			return nil, err
		}
		cs.Oldest = slackMicroTs(max(since, last-c.lookback))
	}
	args := map[string]any{"channel_id": ch, "oldest": cs.Oldest}
	if cs.Cursor != "" {
		args["cursor"] = cs.Cursor
	}
	parts, err := readShrinking(ctx, c.caller, toolSlackReadChannel, args, "limit", &st.PS, slackPageLimit, min(slackPageLimit, max(1, c.maxMsgs-st.N)), slackConcise)
	if err != nil {
		return nil, err
	}
	pg := parseSlack(parts)
	if pg.ChannelName != "" {
		cs.Name = pg.ChannelName
	}
	if isPrivateConversation(ch, cs.Name) {
		return nil, fmt.Errorf("slack-claude: %s is a direct or group message, which is never collected", ch)
	}
	var items []connector.Item
	for _, m := range pg.Messages {
		if err := cs.widen(m.TS); err != nil {
			return nil, err
		}
		got, err := c.messageItems(ctx, st, ch, cs.Name, m)
		if err != nil {
			return nil, err
		}
		items = append(items, got...)
	}
	if pg.NextCursor != "" && len(pg.Messages) > 0 && pg.NextCursor != cs.Cursor {
		cs.Cursor = pg.NextCursor
		return items, nil
	}
	return items, c.finishChannel(st, ch, cs)
}

func (cs *slackChan) widen(ts string) error {
	m, err := slackTsMicro(ts)
	if err != nil {
		return err
	}
	if cs.High == "" {
		cs.High = ts
		return nil
	}
	cur, err := slackTsMicro(cs.High)
	if err != nil {
		return err
	}
	if m > cur {
		cs.High = ts
	}
	return nil
}

// finishChannel moves Last up to High, forgets threads below the lookback
// window and goes to the next channel.
func (c *slackConn) finishChannel(st *slackState, ch string, cs *slackChan) error {
	last, err := slackTsMicro(cs.Last)
	if err != nil {
		return err
	}
	if cs.High != "" {
		high, err := slackTsMicro(cs.High)
		if err != nil {
			return err
		}
		if high > last {
			cs.Last, last = cs.High, high
		}
	}
	cs.High, cs.Oldest, cs.Cursor = "", "", ""
	since, err := slackTsMicro(st.Since)
	if err != nil {
		return err
	}
	cutoff := max(since, last-c.lookback)
	for key := range st.Threads {
		chID, ts, _ := strings.Cut(key, ":")
		if chID != ch {
			continue
		}
		if m, err := slackTsMicro(ts); err != nil || m < cutoff {
			delete(st.Threads, key)
		}
	}
	st.I++
	return nil
}

// messageItems is the message plus, when its reply count changed, the replies.
func (c *slackConn) messageItems(ctx context.Context, st *slackState, ch, name string, m slackMsg) ([]connector.Item, error) {
	var out []connector.Item
	if it, ok := c.item(st, ch, name, m, ""); ok {
		out = append(out, it)
	}
	key := ch + ":" + m.TS
	if m.ReplyCount == 0 || st.Threads[key] == m.ReplyCount {
		return out, nil
	}
	replies, cut, err := c.replies(ctx, st, ch, m.TS)
	if err != nil {
		return nil, err
	}
	if cut && len(out) > 0 {
		out[0].Meta["truncated"] = true // some replies were too large to read
	}
	for _, r := range replies {
		if it, ok := c.item(st, ch, name, r, m.TS); ok {
			out = append(out, it)
		}
	}
	st.Threads[key] = m.ReplyCount
	return out, nil
}

// replies reads a thread and leaves out its parent; cut is true when the
// rest of the thread could not be read even one concise message at a time.
func (c *slackConn) replies(ctx context.Context, st *slackState, ch, ts string) (all []slackMsg, cut bool, err error) {
	cursor := ""
	for range slackMaxThreadPages {
		args := map[string]any{"channel_id": ch, "message_ts": ts}
		if cursor != "" {
			args["cursor"] = cursor
		}
		parts, err := readShrinking(ctx, c.caller, toolSlackReadThread, args, "limit", &st.TPS, slackThreadLimit, slackThreadLimit, slackConcise)
		if errors.Is(err, ErrTooLarge) {
			return all, true, nil
		}
		if err != nil {
			return nil, false, err
		}
		pg := parseSlack(parts)
		for _, m := range pg.Messages {
			if m.TS != ts {
				all = append(all, m)
			}
		}
		if pg.NextCursor == "" || pg.NextCursor == cursor || len(pg.Messages) == 0 {
			return all, false, nil
		}
		cursor = pg.NextCursor
	}
	return all, false, nil
}

// slackConcise is the last try at page size 1.
var slackConcise = map[string]any{"response_format": "concise"}

// readShrinking calls a paged tool with args[sizeKey] = the remembered page
// size (*ps, 0 = def) capped at limitCap. A too-large result halves the size
// and asks again at the same place; at size 1 it asks once more with
// lastTry merged in (if any) before giving up with ErrTooLarge. After a
// success a shrunken size grows back by half towards def.
func readShrinking(ctx context.Context, c Caller, tool string, args map[string]any, sizeKey string, ps *int, def, limitCap int, lastTry map[string]any) ([]string, error) {
	size := def
	if *ps > 0 {
		size = *ps
	}
	size = max(1, min(size, limitCap))
	last := false
	for {
		a := make(map[string]any, len(args)+len(lastTry)+1)
		for k, v := range args {
			a[k] = v
		}
		a[sizeKey] = size
		if last {
			for k, v := range lastTry {
				a[k] = v
			}
		}
		parts, err := snCall(ctx, c, tool, a)
		switch {
		case err == nil:
			if *ps > 0 {
				if *ps = atlGrow(*ps, def); *ps >= def {
					*ps = 0
				}
			}
			return parts, nil
		case !errors.Is(err, ErrTooLarge):
			return nil, err
		case size > 1:
			size = atlShrink(size)
			*ps = size
		case !last && len(lastTry) > 0:
			last = true
		default:
			return nil, err
		}
	}
}

// snCall is call() that reports every form of "the CLI would not pass the
// result on" as ErrTooLarge.
func snCall(ctx context.Context, c Caller, tool string, args map[string]any) ([]string, error) {
	parts, err := call(ctx, c, tool, args)
	if err != nil {
		if errors.Is(err, llm.ErrToolOutputTooLarge) || atlTooLargeText(err.Error()) {
			return nil, fmt.Errorf("%w: %s: %v", ErrTooLarge, tool, err)
		}
		return nil, err
	}
	if raw := strings.TrimSpace(strings.Join(parts, "")); !strings.HasPrefix(raw, "{") && llm.IsOutputTooLarge(raw) {
		return nil, fmt.Errorf("%w: %s", ErrTooLarge, tool)
	}
	return parts, nil
}

var slackWorkspaceLink = regexp.MustCompile(`https://([a-z0-9-]+)\.slack\.com/archives/`)

// workspace is the base of message links: config, else learned from a link
// seen in a message, else slack.com (which redirects a signed-in user).
func (c *slackConn) workspace(st *slackState, body string) string {
	if c.teamURL != "" {
		return c.teamURL
	}
	if st.Team == "" {
		if m := slackWorkspaceLink.FindStringSubmatch(body); m != nil {
			st.Team = "https://" + m[1] + ".slack.com/"
		}
	}
	return slackFirst(st.Team, slackFallbackWorkspace)
}

func (c *slackConn) item(st *slackState, ch, name string, m slackMsg, threadTS string) (connector.Item, bool) {
	body := slackReadable(m.Body)
	if strings.TrimSpace(body) == "" {
		return connector.Item{}, false
	}
	link := c.workspace(st, m.Body) + "archives/" + ch + "/p" + strings.Replace(m.TS, ".", "", 1)
	it := connector.Item{
		Kind:       "slack_msg",
		ExternalID: ch + ":" + m.TS,
		URL:        link,
		Author:     slackFirst(m.Author, m.AuthorID),
		CreatedAt:  slackTsTime(m.TS),
		Version:    m.TS,
		Body:       body,
		Meta:       map[string]any{"channel": ch, "channelName": name, "ts": m.TS, "replyCount": m.ReplyCount, "via": "claude"},
	}
	if threadTS != "" && threadTS != m.TS {
		it.ParentExternalID = ch + ":" + threadTS
		it.URL = link + "?thread_ts=" + threadTS + "&cid=" + ch
	}
	return it, true
}

func slackTsMicro(ts string) (int64, error) {
	sec, frac, _ := strings.Cut(ts, ".")
	s, err := strconv.ParseInt(sec, 10, 64)
	if err != nil {
		return 0, fmt.Errorf("slack-claude: bad ts %q", ts)
	}
	var f int64
	if frac != "" {
		frac = (frac + "000000")[:6]
		if f, err = strconv.ParseInt(frac, 10, 64); err != nil {
			return 0, fmt.Errorf("slack-claude: bad ts %q", ts)
		}
	}
	return s*1_000_000 + f, nil
}

func slackMicroTs(m int64) string { return fmt.Sprintf("%d.%06d", m/1_000_000, m%1_000_000) }

func slackTsTime(ts string) string {
	m, err := slackTsMicro(ts)
	if err != nil {
		return ""
	}
	return time.UnixMicro(m).UTC().Format(time.RFC3339)
}

func viaTrunc(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n]) + "…"
}
