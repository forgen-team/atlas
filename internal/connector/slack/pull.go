package slack

import (
	"context"
	"encoding/json"
	"fmt"
	"net/url"
	"strconv"
	"strings"

	"github.com/forgen-team/atlas/internal/connector"
)

// state is the cursor (JSON). One Pull handles one history page of one
// channel, so a crash resumes at the last stored page.
//
// History comes newest first, so a channel scan walks backwards: Latest is
// the oldest ts seen so far (next page = messages before it), High the newest.
// When the scan reaches the lower bound, Last moves up to High. The lower
// bound is Last minus the thread lookback, so recent threads and edits are
// looked at again; thread replies are only fetched when reply_count differs
// from Threads[channel:ts].
type state struct {
	Since   string                `json:"since"`
	I       int                   `json:"i"` // channel being scanned
	N       int                   `json:"n"` // items emitted in this run
	Ch      map[string]*chanState `json:"ch"`
	Threads map[string]int        `json:"threads"` // "C1:ts" -> reply_count already collected
}

type chanState struct {
	Last   string `json:"last"`
	High   string `json:"high,omitempty"`
	Latest string `json:"latest,omitempty"`
}

func (c *conn) loadState(cursor string) (*state, error) {
	st := &state{Since: c.since}
	if cursor != "" {
		if err := json.Unmarshal([]byte(cursor), st); err != nil {
			return nil, fmt.Errorf("slack: bad cursor: %w", err)
		}
	}
	if st.Ch == nil {
		st.Ch = map[string]*chanState{}
	}
	if st.Threads == nil {
		st.Threads = map[string]int{}
	}
	return st, nil
}

// Pull reads one history page of the channel in progress.
func (c *conn) Pull(ctx context.Context, cursor string) (connector.Batch, string, error) {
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
		cs = &chanState{Last: st.Since}
		st.Ch[ch] = cs
	}
	items, err := c.scanPage(ctx, st, ch, cs)
	if err != nil {
		return connector.Batch{}, "", err
	}
	st.N += len(items)
	done := st.I >= len(c.channels)
	if done || st.N >= c.maxMsgs {
		done = true
		st.N = 0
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

type message struct {
	TS         string `json:"ts"`
	ThreadTS   string `json:"thread_ts"`
	User       string `json:"user"`
	Username   string `json:"username"`
	BotID      string `json:"bot_id"`
	Text       string `json:"text"`
	Subtype    string `json:"subtype"`
	ReplyCount int    `json:"reply_count"`
	BotProfile struct {
		Name string `json:"name"`
	} `json:"bot_profile"`
	Edited struct {
		TS string `json:"ts"`
	} `json:"edited"`
}

// scanPage fetches one history page, its changed threads, and advances st.
func (c *conn) scanPage(ctx context.Context, st *state, ch string, cs *chanState) ([]connector.Item, error) {
	name, err := c.channelName(ctx, ch)
	if err != nil {
		return nil, err
	}
	if err := c.ensureTeam(ctx); err != nil {
		return nil, err
	}
	last, err := tsMicro(cs.Last)
	if err != nil {
		return nil, err
	}
	since, err := tsMicro(st.Since)
	if err != nil {
		return nil, err
	}
	q := url.Values{"channel": {ch}, "limit": {strconv.Itoa(historyLimit)}, "oldest": {microTs(max(since, last-c.lookback))}}
	if cs.Latest != "" {
		q.Set("latest", cs.Latest)
	}
	var page struct {
		Messages []message `json:"messages"`
		HasMore  bool      `json:"has_more"`
	}
	if _, err := c.api.call(ctx, "conversations.history", q, &page); err != nil {
		return nil, err
	}
	var items []connector.Item
	for _, m := range page.Messages {
		if err := cs.widen(m.TS); err != nil {
			return nil, err
		}
		got, err := c.messageItems(ctx, st, ch, name, m)
		if err != nil {
			return nil, err
		}
		items = append(items, got...)
	}
	if page.HasMore && len(page.Messages) > 0 {
		return items, nil
	}
	return items, c.finishChannel(st, ch, cs, since)
}

// widen extends the scanned range [Latest, High] with ts.
func (cs *chanState) widen(ts string) error {
	m, err := tsMicro(ts)
	if err != nil {
		return err
	}
	for _, f := range []struct {
		cur    *string
		better func(a, b int64) bool
	}{{&cs.Latest, func(a, b int64) bool { return a < b }}, {&cs.High, func(a, b int64) bool { return a > b }}} {
		if *f.cur == "" {
			*f.cur = ts
			continue
		}
		cur, err := tsMicro(*f.cur)
		if err != nil {
			return err
		}
		if f.better(m, cur) {
			*f.cur = ts
		}
	}
	return nil
}

// finishChannel moves Last up to High, forgets old threads, goes to the next channel.
func (c *conn) finishChannel(st *state, ch string, cs *chanState, since int64) error {
	last, err := tsMicro(cs.Last)
	if err != nil {
		return err
	}
	if cs.High != "" {
		high, err := tsMicro(cs.High)
		if err != nil {
			return err
		}
		if high > last {
			cs.Last, last = cs.High, high
		}
	}
	cs.High, cs.Latest = "", ""
	cutoff := max(since, last-c.lookback)
	for key := range st.Threads {
		chID, ts, _ := strings.Cut(key, ":")
		if chID != ch {
			continue
		}
		if m, err := tsMicro(ts); err != nil || m < cutoff {
			delete(st.Threads, key)
		}
	}
	st.I++
	return nil
}

func (c *conn) ensureTeam(ctx context.Context) error {
	if c.teamURL != "" {
		return nil
	}
	info, _, err := c.authTest(ctx)
	if err != nil {
		return err
	}
	c.teamURL = strings.TrimRight(info.URL, "/") + "/"
	return nil
}

// messageItems is the message itself plus, for a thread whose reply_count
// changed, its replies.
func (c *conn) messageItems(ctx context.Context, st *state, ch, name string, m message) ([]connector.Item, error) {
	var out []connector.Item
	if wanted(m) {
		it, err := c.item(ctx, ch, name, m)
		if err != nil {
			return nil, err
		}
		out = append(out, it)
	}
	isRoot := m.ThreadTS == "" || m.ThreadTS == m.TS
	key := ch + ":" + m.TS
	if m.ReplyCount == 0 || !isRoot || st.Threads[key] == m.ReplyCount {
		return out, nil
	}
	replies, err := c.replies(ctx, ch, m.TS)
	if err != nil {
		return nil, err
	}
	for _, r := range replies {
		if !wanted(r) {
			continue
		}
		it, err := c.item(ctx, ch, name, r)
		if err != nil {
			return nil, err
		}
		out = append(out, it)
	}
	st.Threads[key] = m.ReplyCount
	return out, nil
}

// wanted drops empty messages and channel/group housekeeping (joins, renames).
func wanted(m message) bool {
	if strings.HasPrefix(m.Subtype, "channel_") || strings.HasPrefix(m.Subtype, "group_") {
		return false
	}
	return strings.TrimSpace(m.Text) != ""
}

// replies returns the thread's answers (the root, messages[0], is left out).
func (c *conn) replies(ctx context.Context, ch, ts string) ([]message, error) {
	var all []message
	cursor := ""
	for {
		q := url.Values{"channel": {ch}, "ts": {ts}, "limit": {strconv.Itoa(historyLimit)}}
		if cursor != "" {
			q.Set("cursor", cursor)
		}
		var page struct {
			Messages []message `json:"messages"`
			HasMore  bool      `json:"has_more"`
			Meta     struct {
				NextCursor string `json:"next_cursor"`
			} `json:"response_metadata"`
		}
		if _, err := c.api.call(ctx, "conversations.replies", q, &page); err != nil {
			return nil, err
		}
		for _, m := range page.Messages {
			if m.TS != ts {
				all = append(all, m)
			}
		}
		if !page.HasMore || page.Meta.NextCursor == "" {
			return all, nil
		}
		cursor = page.Meta.NextCursor
	}
}

func (c *conn) item(ctx context.Context, ch, name string, m message) (connector.Item, error) {
	body, err := readable(m.Text, func(id string) (string, error) { return c.userName(ctx, id) })
	if err != nil {
		return connector.Item{}, err
	}
	author := firstNonEmpty(m.Username, m.BotProfile.Name, m.BotID)
	if m.User != "" {
		if author, err = c.userName(ctx, m.User); err != nil {
			return connector.Item{}, err
		}
	}
	link := c.teamURL + "archives/" + ch + "/p" + strings.Replace(m.TS, ".", "", 1)
	it := connector.Item{
		Kind:       "slack_msg",
		ExternalID: ch + ":" + m.TS,
		URL:        link,
		Author:     author,
		CreatedAt:  tsTime(m.TS),
		Version:    firstNonEmpty(m.Edited.TS, m.TS),
		Body:       body,
		Meta:       map[string]any{"channel": ch, "channelName": name, "ts": m.TS, "replyCount": m.ReplyCount},
	}
	if m.Edited.TS != "" {
		it.UpdatedAt = tsTime(m.Edited.TS)
	}
	if m.ThreadTS != "" && m.ThreadTS != m.TS {
		it.ParentExternalID = ch + ":" + m.ThreadTS
		it.URL = link + "?thread_ts=" + m.ThreadTS + "&cid=" + ch
	}
	return it, nil
}
