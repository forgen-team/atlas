package audit

import (
	"context"
	"errors"
	"regexp"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/forgen-team/atlas/internal/i18n"
	"github.com/forgen-team/atlas/internal/impact"
	"github.com/forgen-team/atlas/internal/impactask"
)

// AskVersion is the judging version of askRecall.
const AskVersion = 1

// askSample is one PR title asked as a question.
type askSample struct {
	PR       string   `json:"pr"`
	Source   string   `json:"source"`
	Question string   `json:"question"`
	Targets  int      `json:"targets"`
	Files    int      `json:"files"`
	Found    int      `json:"found"`
	Missed   []string `json:"missed,omitempty"`
}

var (
	// a ticket key (SH12-103), a bracketed tag ([결제단말기], [백머지]) or a
	// parenthesized key or branch ((SH12-157), (release/20261214))
	titleNoiseRe = regexp.MustCompile(`\[[^\]]*\]|\((?:[A-Z][A-Z0-9]*-\d+|[\w.-]+/[\w./-]+|develop|main)\)|\b[A-Z][A-Z0-9]*-\d+\b`)
	// a parenthesized branch name ((release/20261214), (develop))
	titleBranchRe = regexp.MustCompile(`\((?:[\w.-]+/[\w./-]+|develop|main)\)`)
	// a conventional commit prefix (feat(bi):, fix:, chore(deps):)
	titlePrefixRe = regexp.MustCompile(`^\s*[a-zA-Z]+(?:\([^)]*\))?!?:\s*`)
	// merges, back-merges and reverts change what another PR changed
	titleSkipRe = regexp.MustCompile(`(?i)백머지|backmerge|back-merge|\bmerge\b|revert|되돌|→|->|\brelease\b`)
)

// askMinWords: a title asks something with at least this many Korean or
// English words of two letters or more.
const askMinWords = 3

// prQuestion is the PR title as a question: ticket keys, tags and the commit
// prefix cut; "" for a merge, a back-merge, a revert or a title too short.
func prQuestion(title string) string {
	// the branch a PR went to ((release/20261214)) is not a merge of it
	q := titleBranchRe.ReplaceAllString(title, " ")
	if titleSkipRe.MatchString(q) {
		return ""
	}
	q = titleNoiseRe.ReplaceAllString(q, " ")
	q = titlePrefixRe.ReplaceAllString(q, "")
	q = strings.Join(strings.Fields(q), " ")
	words := 0
	for _, w := range strings.FieldsFunc(q, func(r rune) bool { return !unicode.IsLetter(r) }) {
		if utf8.RuneCountInString(w) >= 2 {
			words++
		}
	}
	if words < askMinWords {
		return ""
	}
	return q
}

// askRecall: recent merged PRs' titles asked as impact questions — the share
// of the PRs' changed code files the answer lists.
func askRecall(ctx context.Context, e *env) Metric {
	m := Metric{Key: MAskRecall, Label: i18n.T("srv.audit.ask.label"), HigherIsBetter: true,
		Definition: i18n.T("srv.audit.ask.definition"),
		Condition:  i18n.T("srv.audit.ask.condition", e.p.AskSample, e.p.PRFilesMax, impact.DefaultDepth), Version: AskVersion}
	idx, err := e.pullRequests(ctx)
	if err != nil {
		return failed(m, err)
	}
	if len(idx.linked) == 0 {
		return noData(m, i18n.T("srv.audit.no_linked_pr"))
	}
	indexed, err := indexedFiles(ctx, e.db, true)
	if err != nil {
		return failed(m, err)
	}
	queues := map[string][]*pullRequest{}
	for _, p := range idx.linked {
		queues[p.source] = append(queues[p.source], p)
	}
	order := sortedKeys(queues)
	var samples []askSample
	for len(samples) < e.p.AskSample {
		progressed := false
		for _, src := range order {
			if len(samples) >= e.p.AskSample {
				break
			}
			for len(queues[src]) > 0 {
				p := queues[src][0]
				queues[src] = queues[src][1:]
				progressed = true
				s, ok, err := measureAsk(ctx, e, p, indexed[p.sourceID])
				if err != nil {
					return failed(m, err)
				}
				if ok {
					samples = append(samples, s)
					break
				}
			}
		}
		if !progressed {
			break
		}
	}
	if len(samples) == 0 {
		return noData(m, i18n.T("srv.audit.ask.no_match"))
	}
	found, files, hit, none := 0, 0, 0, 0
	for _, s := range samples {
		found += s.Found
		files += s.Files
		if s.Found > 0 {
			hit++
		}
		if s.Targets == 0 {
			none++
		}
	}
	m = okMetric(m, found, files)
	m.Sample = samples
	m.Extra = map[string]any{"prs": len(samples), "hitPRs": hit, "noTarget": none}
	m.Display += i18n.T("srv.audit.ask.display", hit, len(samples), none)
	return m
}

// measureAsk asks one PR's title; ok is false when the PR does not qualify
// (no question in the title, no indexed code file, too many files).
func measureAsk(ctx context.Context, e *env, p *pullRequest, indexed map[string]bool) (askSample, bool, error) {
	q := prQuestion(p.title)
	if q == "" || len(p.files) > e.p.PRFilesMax {
		return askSample{}, false, nil
	}
	var in []string
	for _, f := range p.files {
		if indexed[f.Path] {
			in = append(in, f.Path)
		}
	}
	if len(in) == 0 {
		return askSample{}, false, nil
	}
	s := askSample{PR: p.externalID, Source: p.source, Question: q, Files: len(in)}
	targets, err := impactask.Find(ctx, e.db, e.workspaceID, q)
	if err != nil {
		return s, false, err
	}
	s.Targets = len(targets)
	got := map[string]bool{}
	if len(targets) > 0 {
		asOf, err := e.couplingsAsOf(ctx, p)
		if err != nil {
			return s, false, err
		}
		input := impact.Input{Kind: impact.KindSymbols, NoLLM: true, Couplings: asOf, HintSymbolIDs: impactask.Hints(ctx, e.db, q)}
		for _, t := range targets {
			input.Targets = append(input.Targets, t.Key)
		}
		g, err := e.deps.Analyze(ctx, e.db, input)
		if err != nil && !errors.Is(err, impact.ErrBadInput) {
			return s, false, err
		}
		if err == nil {
			got = resultSet(g)
			for _, n := range g.More { // folded under "더 보기", still listed
				got[n.Source+"\x00"+n.Path] = true
			}
		}
	}
	for _, f := range in {
		if got[p.source+"\x00"+f] {
			s.Found++
		} else if len(s.Missed) < missedShown {
			s.Missed = append(s.Missed, f)
		}
	}
	return s, true, nil
}
