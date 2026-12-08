package ask

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"path"
	"regexp"
	"strings"

	"github.com/forgen-team/atlas/internal/evidence"
	"github.com/forgen-team/atlas/internal/i18n"
	"github.com/forgen-team/atlas/internal/impact"
	"github.com/forgen-team/atlas/internal/verify"
)

// 결정 27: 답 아래 "물을 질문" 은 사용자가 답할 칸이 아니라 근거로 확인 못 한 것이다.
// 항목마다 본 근거(E id) · 빠진 것 · 다음에 볼 곳(근거 묶음·색인에 있는 이름만) ·
// 물어볼 사람(그 코드를 최근 고친 사람, git 이력에서 서버가 채운다)을 붙인다.

// maxLookNext caps the places to look next of one unknown.
const maxLookNext = 3

// modelUnknown is one unknown as the model writes it. AskWho is not asked
// for: people come from the history, and a name the model adds anyway is
// dropped (and listed in Removed) unless the history has it.
type modelUnknown struct {
	Question    string   `json:"question"`
	Why         string   `json:"why"`
	EvidenceIDs []string `json:"evidenceIds"`
	Missing     string   `json:"missing"`
	LookNext    []string `json:"lookNext"`
	AskWho      []string `json:"askWho"`
}

// UnknownPerson is someone who changed the code of an unknown lately
// (impact.RecentPeople), never a name the model wrote.
type UnknownPerson struct {
	Name    string `json:"name"`
	Commits int    `json:"commits,omitempty"`
	LastAt  string `json:"lastAt,omitempty"`
	Window  string `json:"window,omitempty"`
}

// unknownCheck verifies the details of unknowns against the pack, the code
// index of the pack's snapshots and the history. Lookups are cached.
type unknownCheck struct {
	ctx       context.Context
	db        *sql.DB
	pack      Pack
	sent      []string
	snapshots []string
	names     map[string]place // name → where it is (pack names, the index, then the sent evidence text)
	sources   map[string]string
}

// place is a resolved name and the file it lies in (subject "" when not a code file).
type place struct {
	ok      bool
	subject string // "<source>:<path>" for the history
}

func newUnknownCheck(ctx context.Context, db *sql.DB, pack Pack, sent []string) *unknownCheck {
	return &unknownCheck{ctx: ctx, db: db, pack: pack, sent: sent, snapshots: splitGroup(pack.SnapshotGroup),
		names: map[string]place{}, sources: map[string]string{}}
}

// add appends the model's unknowns, each with its checked details; what the
// check drops goes to Removed like a dropped citation.
func (c *unknownCheck) add(a *Answer, list []modelUnknown) error {
	for _, u := range list {
		q := strings.TrimSpace(u.Question)
		if q == "" {
			continue
		}
		out := Unknown{Question: q, Why: strings.TrimSpace(u.Why), Missing: strings.TrimSpace(u.Missing)}
		if out.Why == "" {
			out.Why = out.Missing // the question card (카드로 저장) keeps the why
		}
		for _, raw := range u.EvidenceIDs {
			ref, reason := c.ref(raw)
			if reason != "" {
				a.drop(q, strings.TrimSpace(raw), reasonText(reason))
				continue
			}
			if ref != "" && !contains(out.EvidenceIDs, ref) {
				out.EvidenceIDs = append(out.EvidenceIDs, ref)
			}
		}
		for _, raw := range u.LookNext {
			name := cleanName(raw)
			if name == "" || contains(out.LookNext, name) || len(out.LookNext) >= maxLookNext {
				continue
			}
			p, err := c.resolve(name)
			if err != nil {
				return err
			}
			if !p.ok {
				a.drop(q, name, i18n.T("srv.ask.removed.unknown_name"))
				continue
			}
			out.LookNext = append(out.LookNext, name)
		}
		if err := c.people(&out); err != nil {
			return err
		}
		for _, raw := range u.AskWho {
			if name := strings.TrimSpace(raw); name != "" && !hasPerson(out.AskWho, name) {
				a.drop(q, name, i18n.T("srv.ask.removed.unknown_person"))
			}
		}
		a.Unknowns = append(a.Unknowns, out)
	}
	return nil
}

// drop records one detail of an unknown the check removed.
func (a *Answer) drop(question, what, reason string) {
	a.Removed = append(a.Removed, Removed{Claim: question, Ref: what, Reason: reason})
	a.RemovedEvidence++
}

// ref checks one evidence id: the normalized ref, or the verify reason code it fails with.
func (c *unknownCheck) ref(raw string) (string, string) {
	ref := verify.NormRef(raw)
	if ref == "" {
		return "", ""
	}
	if !contains(c.sent, ref) {
		for _, it := range c.pack.Items {
			if it.Ref == ref {
				return "", "not_allowed"
			}
		}
		return "", "unknown_id"
	}
	return ref, ""
}

// cleanName strips the code marks a model puts around a name.
func cleanName(raw string) string {
	s := strings.Trim(strings.TrimSpace(raw), "`'\"")
	s = strings.TrimSuffix(strings.TrimSpace(s), "()")
	return strings.TrimPrefix(s, "./")
}

// resolve finds a name among the pack's files, symbols and labels, then in
// the code index (files and symbols) of the pack's snapshots.
func (c *unknownCheck) resolve(name string) (place, error) {
	if p, ok := c.names[name]; ok {
		return p, nil
	}
	p, err := c.lookup(name)
	if err != nil {
		return place{}, err
	}
	c.names[name] = p
	return p, nil
}

func (c *unknownCheck) lookup(name string) (place, error) {
	for _, it := range c.pack.Items {
		l := it.Evidence.Locator
		_, sym, _ := strings.Cut(l.Symbol, "#")
		if name == it.Label || (l.Path != "" && (name == l.Path || name == path.Base(l.Path))) || (sym != "" && (name == l.Symbol || name == sym)) {
			subject, err := c.subject(it.Evidence)
			return place{ok: true, subject: subject}, err
		}
	}
	if p, err := c.indexed(name); p.ok || err != nil {
		return p, err
	}
	return c.inQuote(name)
}

// indexed finds a name in the code index of the pack's snapshots: a file
// (whole path, its tail, or "<repo>/<path>" as the pack labels write it) or a symbol.
func (c *unknownCheck) indexed(name string) (place, error) {
	if len(c.snapshots) == 0 {
		return place{}, nil
	}
	in := strings.TrimSuffix(strings.Repeat("?,", len(c.snapshots)), ",")
	args := func(extra ...any) []any {
		out := make([]any, 0, len(c.snapshots)+len(extra))
		for _, s := range c.snapshots {
			out = append(out, s)
		}
		return append(out, extra...)
	}
	var src, file string
	err := c.db.QueryRowContext(c.ctx, `SELECT s.source_id, f.path FROM files f JOIN snapshots s ON s.id = f.snapshot_id JOIN sources so ON so.id = s.source_id
		WHERE f.snapshot_id IN (`+in+`) AND (f.path = ? OR substr(f.path, -length(?) - 1) = '/' || ? OR so.name || '/' || f.path = ?)
		ORDER BY f.path LIMIT 1`, args(name, name, name, name)...).Scan(&src, &file)
	if errors.Is(err, sql.ErrNoRows) {
		err = c.db.QueryRowContext(c.ctx, `SELECT s.source_id, f.path FROM symbols y JOIN files f ON f.id = y.file_id JOIN snapshots s ON s.id = f.snapshot_id
			WHERE f.snapshot_id IN (`+in+`) AND (y.name = ? OR y.symbol_path = ? OR substr(y.symbol_path, -length(?) - 1) = '#' || ?)
			ORDER BY f.path, y.start_line LIMIT 1`, args(name, name, name, name)...).Scan(&src, &file)
	}
	if errors.Is(err, sql.ErrNoRows) {
		return place{}, nil
	}
	if err != nil {
		return place{}, fmt.Errorf("ask: look next %q: %w", name, err)
	}
	return place{ok: true, subject: src + ":" + file}, nil
}

// reIdent is a code name as it is written in code (a.b.c allowed).
var reIdent = regexp.MustCompile(`^[A-Za-z_$][A-Za-z0-9_$]*(\.[A-Za-z_$][A-Za-z0-9_$]*)*$`)

// inQuote finds a code name written word for word in the text of a sent
// evidence item (a function the index did not list, e.g. an object method,
// or a call such as this.service.method).
func (c *unknownCheck) inQuote(name string) (place, error) {
	if !reIdent.MatchString(name) {
		return place{}, nil
	}
	word := regexp.MustCompile(`(^|[^A-Za-z0-9_$])` + regexp.QuoteMeta(name) + `($|[^A-Za-z0-9_$])`)
	for _, it := range c.pack.Items {
		if contains(c.sent, it.Ref) && word.MatchString(it.Evidence.Quote) {
			subject, err := c.subject(it.Evidence)
			return place{ok: true, subject: subject}, err
		}
	}
	return place{}, nil
}

// subject is the history subject of a code evidence ("" for other kinds).
func (c *unknownCheck) subject(ev evidence.Evidence) (string, error) {
	l := ev.Locator
	if ev.Kind != evidence.KindCodeSpan || l.Path == "" || l.SnapshotID == "" {
		return "", nil
	}
	src, ok := c.sources[l.SnapshotID]
	if !ok {
		err := c.db.QueryRowContext(c.ctx, `SELECT source_id FROM snapshots WHERE id = ?`, l.SnapshotID).Scan(&src)
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return "", fmt.Errorf("ask: snapshot source: %w", err)
		}
		c.sources[l.SnapshotID] = src
	}
	if src == "" {
		return "", nil
	}
	return src + ":" + l.Path, nil
}

// people fills AskWho: who changed the unknown's code (its evidence and the
// places to look next) within the recent window — nobody when no one did.
func (c *unknownCheck) people(u *Unknown) error {
	var subjects []string
	addSubject := func(s string) {
		if s != "" && !contains(subjects, s) {
			subjects = append(subjects, s)
		}
	}
	for _, ref := range u.EvidenceIDs {
		for _, it := range c.pack.Items {
			if it.Ref == ref {
				s, err := c.subject(it.Evidence)
				if err != nil {
					return err
				}
				addSubject(s)
			}
		}
	}
	for _, name := range u.LookNext {
		p, err := c.resolve(name)
		if err != nil {
			return err
		}
		addSubject(p.subject)
	}
	people, err := impact.RecentPeople(c.ctx, c.db, subjects)
	if err != nil {
		return err
	}
	for _, p := range people {
		if p.DisplayName != "" {
			u.AskWho = append(u.AskWho, UnknownPerson{Name: p.DisplayName, Commits: p.Commits, LastAt: p.LastAt, Window: p.Window})
		}
	}
	return nil
}

func hasPerson(list []UnknownPerson, name string) bool {
	for _, p := range list {
		if strings.EqualFold(p.Name, name) {
			return true
		}
	}
	return false
}
