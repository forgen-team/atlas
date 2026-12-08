package eval

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"regexp"
	"sort"
	"strings"
	"unicode/utf8"
)

// Source kinds a draft can start from (raw_items.kind; token and via-Claude
// connectors write the same kinds). Comments and thread replies are read
// together with their parent, never as candidates of their own.
const (
	DraftKindIssue = "issue"
	DraftKindDoc   = "doc"
	DraftKindSlack = "slack_msg"
	DraftKindPR    = "pr"
)

// DraftKinds lists every candidate kind in the order picks rotate over them.
var DraftKinds = []string{DraftKindIssue, DraftKindDoc, DraftKindSlack, DraftKindPR}

// childKinds are the replies counted for (and sent with) their parent item.
var childKinds = []string{"issue_comment", "pr_comment", "slack_msg"}

// minDraftRunes: shorter material (title, body and replies together) rarely
// holds a rule or a reason worth a question [추정 — 첫 실측 뒤 조정].
const minDraftRunes = 300

// cueWords are general words of rules, reasons, decisions and flows — never
// company or domain terms. Each distinct cue found adds one point (up to maxCues).
var cueWords = []string{
	"결정", "정책", "규칙", "이유", "왜", "때문", "원인", "배경", "흐름", "순서", "절차", "단계", "조건", "기준", "예외",
	"금지", "반드시", "해야", "하지 않", "대신", "변경", "합의", "제약", "주의", "영향",
	"decision", "decided", "policy", "rule", "because", "reason", "why", "root cause", "flow", "step",
	"must", "should", "instead", "constraint", "trade-off", "workaround",
}

const maxCues = 8

// rePlumbing marks release, merge and revert items: they list other work
// instead of explaining one change.
var rePlumbing = regexp.MustCompile(`(?i)^\s*(\[?release|merge\b|revert\b|bump\b|릴리스|배포\s*\d)`)

// candidate is one raw item a question may be drafted from.
type candidate struct {
	ID, SourceID, Kind, ExternalID, URL, Title, Body string
	Meta                                             map[string]any
	Updated                                          string
	Replies, ReplyRunes                              int
	Score                                            int
}

// Ref is where the answer is written, as the golden-set refs name places
// (docs/EVAL.md §1): ticket key, document title, PR number, Slack link.
func (c candidate) Ref() string {
	switch c.Kind {
	case DraftKindIssue:
		return c.ExternalID
	case DraftKindDoc:
		if t := strings.TrimSpace(c.Title); t != "" {
			return t
		}
		return c.ExternalID
	case DraftKindSlack:
		if c.URL != "" {
			return c.URL
		}
		return c.ExternalID
	case DraftKindPR:
		return "PR " + c.ExternalID
	}
	return c.ExternalID
}

// score is deterministic: length, rule/reason cues, replies, finished state,
// minus release/merge plumbing. 0 = not a candidate.
func (c candidate) score() int {
	runes := utf8.RuneCountInString(c.Title) + utf8.RuneCountInString(c.Body) + c.ReplyRunes
	if runes < minDraftRunes {
		return 0
	}
	s := min(runes/400, 5)
	text := strings.ToLower(c.Title + "\n" + c.Body)
	cues := 0
	for _, w := range cueWords {
		if cues < maxCues && strings.Contains(text, w) {
			cues++
		}
	}
	s += cues + min(c.Replies, 5)
	if c.finished() {
		s += 2
	}
	if rePlumbing.MatchString(c.Title) {
		s -= 6
	}
	return max(s, 0)
}

// finished: a resolved issue or a merged PR records what was actually decided.
func (c candidate) finished() bool {
	for _, k := range []string{"status_category", "state", "status"} {
		v, _ := c.Meta[k].(string)
		switch strings.ToLower(v) {
		case "done", "완료", "merged", "closed", "resolved", "fixed":
			return true
		}
	}
	return false
}

// pickCandidates scores every root item of the given kinds and takes up to n,
// rotating over the kinds (in DraftKinds order) so each kind gets its share,
// and within a kind over its sources and repos (spreadBySource).
// Items whose ref is in skip (already drafted) are left out. Ties go to the
// newer item, then the id, so the same data always gives the same picks.
func pickCandidates(ctx context.Context, db *sql.DB, kinds []string, n int, skip map[string]bool) ([]candidate, int, error) {
	replies, err := replyStats(ctx, db)
	if err != nil {
		return nil, 0, err
	}
	byKind := map[string][]candidate{}
	total := 0
	for _, k := range kinds {
		list, err := scoredItems(ctx, db, k, replies, skip)
		if err != nil {
			return nil, 0, err
		}
		byKind[k] = list
		total += len(list)
	}
	var out []candidate
	for round := 0; len(out) < n; round++ {
		added := false
		for _, k := range DraftKinds {
			if round < len(byKind[k]) && len(out) < n {
				out = append(out, byKind[k][round])
				added = true
			}
		}
		if !added {
			break
		}
	}
	return out, total, nil
}

type replyStat struct{ n, runes int }

// replyStats counts the comments / thread replies of every parent at once.
func replyStats(ctx context.Context, db *sql.DB) (map[string]replyStat, error) {
	rows, err := db.QueryContext(ctx, `SELECT source_id, parent_external_id, COUNT(*), COALESCE(SUM(length(body)), 0)
		FROM raw_items WHERE kind IN (`+placeholders(len(childKinds))+`) AND COALESCE(parent_external_id, '') <> ''
		GROUP BY source_id, parent_external_id`, anyStrings(childKinds)...)
	if err != nil {
		return nil, fmt.Errorf("eval: draft reply stats: %w", err)
	}
	defer rows.Close()
	out := map[string]replyStat{}
	for rows.Next() {
		var src, parent string
		var st replyStat
		if err := rows.Scan(&src, &parent, &st.n, &st.runes); err != nil {
			return nil, err
		}
		out[src+"\x00"+parent] = st
	}
	return out, rows.Err()
}

func scoredItems(ctx context.Context, db *sql.DB, kind string, replies map[string]replyStat, skip map[string]bool) ([]candidate, error) {
	q := `SELECT id, source_id, kind, external_id, COALESCE(url, ''), COALESCE(title, ''), body, meta_json,
		COALESCE(NULLIF(updated_at, ''), created_at, '') FROM raw_items WHERE kind = ?`
	if kind == DraftKindSlack { // thread roots and lone messages only
		q += ` AND (COALESCE(parent_external_id, '') = '' OR parent_external_id = external_id)`
	}
	rows, err := db.QueryContext(ctx, q, kind)
	if err != nil {
		return nil, fmt.Errorf("eval: draft candidates: %w", err)
	}
	defer rows.Close()
	var out []candidate
	for rows.Next() {
		var c candidate
		var meta string
		if err := rows.Scan(&c.ID, &c.SourceID, &c.Kind, &c.ExternalID, &c.URL, &c.Title, &c.Body, &meta, &c.Updated); err != nil {
			return nil, err
		}
		_ = json.Unmarshal([]byte(meta), &c.Meta) // a broken meta only loses the finished bonus
		st := replies[c.SourceID+"\x00"+c.ExternalID]
		c.Replies, c.ReplyRunes = st.n, st.runes
		if c.Score = c.score(); c.Score > 0 && !skip[c.Ref()] {
			out = append(out, c)
		}
	}
	sort.SliceStable(out, func(i, j int) bool {
		a, b := out[i], out[j]
		if a.Score != b.Score {
			return a.Score > b.Score
		}
		if a.Updated != b.Updated {
			return a.Updated > b.Updated
		}
		return a.ID < b.ID
	})
	return spreadBySource(out), rows.Err()
}

// group is where a candidate came from: its source and, for a PR, its repo
// (one Bitbucket/GitHub source holds many repos).
func (c candidate) group() string {
	repo, _ := c.Meta["repo"].(string)
	return c.SourceID + "\x00" + repo
}

// spreadBySource rotates over the groups of a score-sorted list so one busy
// repo or space does not take every pick. Groups go in the order of their
// best item; within a group the score order is kept.
func spreadBySource(sorted []candidate) []candidate {
	var order []string
	groups := map[string][]candidate{}
	for _, c := range sorted {
		g := c.group()
		if _, ok := groups[g]; !ok {
			order = append(order, g)
		}
		groups[g] = append(groups[g], c)
	}
	out := make([]candidate, 0, len(sorted))
	for round := 0; len(out) < len(sorted); round++ {
		for _, g := range order {
			if round < len(groups[g]) {
				out = append(out, groups[g][round])
			}
		}
	}
	return out
}

func placeholders(n int) string {
	return strings.TrimSuffix(strings.Repeat("?, ", n), ", ")
}

func anyStrings(in []string) []any {
	out := make([]any, len(in))
	for i, s := range in {
		out[i] = s
	}
	return out
}
