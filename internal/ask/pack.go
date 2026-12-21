// Package ask answers questions about a workspace (design §6.2 L6, §3 S5).
// It builds an evidence pack deterministically from the indexes (cards,
// code, symbols/tables/routes, documents and tickets), asks the model through
// internal/egress to answer only from that pack, verifies every citation
// locally before anything is shown (§6.4), grades claims from the evidence
// (§4.4), and keeps threads, turns and prediction diffs.
package ask

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"fmt"
	"path/filepath"
	"sort"
	"strconv"
	"strings"

	"github.com/forgen-team/atlas/internal/cards"
	"github.com/forgen-team/atlas/internal/egress"
	"github.com/forgen-team/atlas/internal/evidence"
	"github.com/forgen-team/atlas/internal/filerole"
)

// Pack sources, in the order the round-robin picks from them.
const (
	SourceCard   = "card"   // evidence of existing knowledge cards
	SourceSymbol = "symbol" // symbols, DB tables, route handlers
	SourceCode   = "code"   // full-text code search
	SourceItem   = "item"   // documents, tickets, PRs, Slack
)

var sourceOrder = []string{SourceCard, SourceSymbol, SourceMeaning, SourceCode, SourceItem}

// MaxItems caps a pack (design §6.2: an L6 pack holds up to 40).
const MaxItems = 30

// Item is one evidence candidate of a pack. Ref (E1…) is what the model
// cites. Evidence is built, not saved — except card evidence, whose ID is set.
type Item struct {
	Ref       string   `json:"ref"`
	Source    string   `json:"source"`
	Score     int      `json:"score"`
	Matched   []string `json:"matched"`
	Label     string   `json:"label"`
	CardID    string   `json:"cardId,omitempty"`
	CardTitle string   `json:"cardTitle,omitempty"`
	// CardStatus is the card's review status: evidence of a card nobody
	// confirmed yet is shown as "확인 전".
	CardStatus string            `json:"cardStatus,omitempty"`
	Claim      string            `json:"claim,omitempty"`
	Evidence   evidence.Evidence `json:"evidence"`
}

// Pack is the evidence the answer may use. Same snapshot + same question →
// same pack (Hash), which the reproducibility metric (§1.3) relies on.
type Pack struct {
	Question      string    `json:"question"`
	SnapshotGroup string    `json:"snapshotGroup"`
	Concepts      []Concept `json:"concepts"`
	Items         []Item    `json:"items"`
	Hash          string    `json:"hash"`
	// Hidden counts the candidates left out as noise (tests, generated
	// files, excluded paths, code of doc repositories); 0 with the noise included.
	Hidden int `json:"hidden,omitempty"`
	// Flow is the static call chain of the API the question is about, when
	// one was found; its steps' code are the first items (SourceFlow).
	Flow *PackFlow `json:"flow,omitempty"`
	// Intent is IntentImpact when the question asks what a change reaches;
	// Impact is then its impact map (SourceImpact items), when tables were found.
	Intent string      `json:"intent,omitempty"`
	Impact *PackImpact `json:"impact,omitempty"`
}

// key identifies the place an item points at (for dedupe and the hash).
func (it Item) key() string {
	ev := it.Evidence
	switch {
	case ev.ID != "":
		return "ev:" + ev.ID
	case ev.Kind == evidence.KindCodeSpan:
		return fmt.Sprintf("code:%s:%s:%d-%d", ev.Locator.SnapshotID, ev.Locator.Path, ev.Locator.StartLine, ev.Locator.EndLine)
	}
	return "item:" + ev.Locator.ItemID + ":" + egress.SHA256(ev.Quote)[:12]
}

// BuildPack searches every source for the question's concepts and picks up
// to MaxItems candidates, alternating sources so one kind cannot crowd out
// the rest. Ordering is fully determined by scores and keys.
func BuildPack(ctx context.Context, db *sql.DB, workspaceID, question string) (Pack, error) {
	return BuildPackWith(ctx, db, workspaceID, question, nil)
}

// BuildPackWith is BuildPack with a model that picks the flow's start point
// among the traced ones (nil: the scored order).
func BuildPackWith(ctx context.Context, db *sql.DB, workspaceID, question string, client *egress.Client) (Pack, error) {
	return buildPack(ctx, db, workspaceID, question, impactQuestion(question), impactValueItems, client)
}

// buildPack is BuildPack; impact reads the question as a change to the code
// (the 변경 영향 screen asks only those, its words or not).
// valueN is how many value places the pack takes: the answer of the 기능
// screen keeps its budget for the flow; Reach hands them all to the graph.
func buildPack(ctx context.Context, db *sql.DB, workspaceID, question string, impact bool, valueN int, client *egress.Client) (Pack, error) {
	group, err := cards.CurrentSnapshotGroup(ctx, db)
	if err != nil {
		return Pack{}, err
	}
	concepts, err := ConceptsFor(ctx, db, question)
	if err != nil {
		return Pack{}, err
	}
	p := Pack{Question: question, SnapshotGroup: group, Concepts: concepts, Items: []Item{}}
	if impact {
		p.Intent, p.Concepts = IntentImpact, subjectConcepts(concepts)
	}
	if len(p.Concepts) == 0 {
		p.Hash = hashItems(nil)
		return p, nil
	}
	nf, err := filerole.ForContext(ctx, db)
	if err != nil {
		return Pack{}, err
	}
	s := searcher{db: db, ws: workspaceID, concepts: p.Concepts, snapshots: splitGroup(group), question: question, impact: impact, llm: client}
	bySource := map[string][]Item{}
	for _, src := range sourceOrder {
		list, err := s.search(ctx, src)
		if err != nil {
			return Pack{}, fmt.Errorf("ask: search %s: %w", src, err)
		}
		var hidden int
		list, hidden = dropNoise(list, nf)
		p.Hidden += hidden
		if src == SourceMeaning {
			// near by meaning, not by the question's words: no word count
			bySource[src] = list
			continue
		}
		bySource[src] = adjust(list, (meaningful(p.Concepts)+1)/2)
	}
	dropAside(bySource, p.Concepts)
	flowItems, pf, chain, err := s.flowItems(ctx, bySource)
	if err != nil {
		return Pack{}, fmt.Errorf("ask: flow: %w", err)
	}
	if !impact && pf != nil {
		keepInScope(bySource, pf.scope)
	}
	taken := append([]Item{}, flowItems...)
	var pi *PackImpact
	if impact {
		targets, err := s.impactTargets(ctx, chain, flowItems)
		if err != nil {
			return Pack{}, fmt.Errorf("ask: impact: %w", err)
		}
		var vals *ImpactTable
		if pf != nil {
			if vals, err = s.valuePlaces(ctx, pf.values, targets, flowItems, nf); err != nil {
				return Pack{}, fmt.Errorf("ask: impact values: %w", err)
			}
		}
		budget := impactMaxItems
		if vals != nil {
			budget -= min(len(vals.Places), valueN)
		}
		impactItems, m, hidden, err := s.impactItems(ctx, targets, flowItems, nf, budget)
		if err != nil {
			return Pack{}, fmt.Errorf("ask: impact: %w", err)
		}
		pi, p.Hidden = m, p.Hidden+hidden
		taken = append(taken, impactItems...)
		if vals != nil {
			valueItems, err := s.valueItems(ctx, vals, taken, valueN)
			if err != nil {
				return Pack{}, fmt.Errorf("ask: impact values: %w", err)
			}
			taken = append(taken, valueItems...)
			if pi == nil {
				pi = &PackImpact{}
			}
			pi.Tables = append(pi.Tables, *vals)
		}
	}
	p.Items = append(taken, pick(bySource, MaxItems-len(taken), taken)...)
	sortItems(p.Items)
	for i := range p.Items {
		p.Items[i].Ref = "E" + strconv.Itoa(i+1)
		p.Items[i].Label = egress.Label(p.Items[i].Evidence)
	}
	p.Flow = linkFlow(pf, flowItems, p.Items)
	p.Impact = linkImpact(pi, p.Items)
	p.Hash = hashItems(p.Items)
	return p, nil
}

// adjust drops candidates matching fewer than need concepts (a hit on one
// word of a three-word question is noise), favours implementation files
// over tests and data files, and sorts.
func adjust(list []Item, need int) []Item {
	out := list[:0]
	for _, it := range list {
		if len(it.Matched) < need {
			continue
		}
		it.Score += pathAdjust(it.Evidence.Locator.Path)
		out = append(out, it)
	}
	sortItems(out)
	return out
}

// dropNoise leaves out code evidence the noise filter rejects (nf nil keeps all).
func dropNoise(list []Item, nf *filerole.Filter) ([]Item, int) {
	if nf == nil {
		return list, 0
	}
	out, hidden := list[:0], 0
	for _, it := range list {
		l := it.Evidence.Locator
		if it.Evidence.Kind == evidence.KindCodeSpan && nf.Evidence(nf.SnapshotSource(l.SnapshotID), l.Path) != "" {
			hidden++
			continue
		}
		out = append(out, it)
	}
	return out, hidden
}

// dropAside leaves out READMEs, other prose files and CI settings that only
// share a word or two with the question ("login", "password" in a setup
// guide), unless the question asks about them or nothing else was found.
func dropAside(bySource map[string][]Item, concepts []Concept) {
	asked := map[string]bool{}
	for _, c := range concepts {
		for _, t := range append([]string{c.Key}, c.Terms...) {
			if k := asideKind(t); k != "" {
				asked[k] = true
			}
		}
	}
	kept, total := map[string][]Item{}, 0
	for src, list := range bySource {
		out := []Item{}
		for _, it := range list {
			if k := asideFile(it); k == "" || asked[k] {
				out = append(out, it)
			}
		}
		kept[src], total = out, total+len(out)
	}
	if total == 0 {
		return
	}
	for src, list := range kept {
		bySource[src] = list
	}
}

const (
	asideDocs = "docs"
	asideCI   = "ci"
)

// asideWords: question words that ask about prose files or CI settings.
var asideWords = map[string]string{
	"readme": asideDocs, "docs": asideDocs, "doc": asideDocs, "documentation": asideDocs, "document": asideDocs,
	"changelog": asideDocs, "guide": asideDocs, "setup": asideDocs, "install": asideDocs, "installation": asideDocs,
	"문서": asideDocs, "설명서": asideDocs, "설치": asideDocs,
	"ci": asideCI, "workflow": asideCI, "workflows": asideCI, "pipeline": asideCI, "github": asideCI, "actions": asideCI,
	"deploy": asideCI, "deployment": asideCI, "release": asideCI, "build": asideCI,
	"배포": asideCI, "빌드": asideCI, "파이프라인": asideCI,
}

func asideKind(word string) string { return asideWords[strings.ToLower(word)] }

// asideFile: the kind of a code-index hit that is not code — a prose file
// (README, *.md) or CI settings — or "".
func asideFile(it Item) string {
	if it.Evidence.Kind != evidence.KindCodeSpan {
		return ""
	}
	path := strings.ToLower(it.Evidence.Locator.Path)
	base := filepath.Base(path)
	switch {
	case strings.Contains("/"+path, "/.github/"), strings.Contains("/"+path, "/.circleci/"), strings.HasPrefix(base, ".gitlab-ci"),
		base == ".travis.yml", base == "jenkinsfile", strings.HasPrefix(base, "azure-pipelines"):
		return asideCI
	case strings.HasPrefix(base, "readme"), strings.HasPrefix(base, "changelog"), strings.HasPrefix(base, "contributing"):
		return asideDocs
	}
	switch filepath.Ext(base) {
	case ".md", ".mdx", ".rst", ".adoc":
		return asideDocs
	}
	return ""
}

var (
	codeExts = map[string]bool{".ts": true, ".tsx": true, ".js": true, ".jsx": true, ".mjs": true, ".vue": true, ".go": true, ".py": true,
		".java": true, ".kt": true, ".sql": true, ".prisma": true}
	dataExts = map[string]bool{".json": true, ".lock": true, ".snap": true, ".csv": true, ".txt": true, ".svg": true, ".yaml": true, ".yml": true}
)

func pathAdjust(path string) int {
	if path == "" {
		return 0
	}
	ext := strings.ToLower(filepath.Ext(path))
	switch {
	case filerole.Noise(filerole.Of(path)) || dataExts[ext]:
		return -8
	case codeExts[ext]:
		return 4
	}
	return 0
}

func splitGroup(group string) []string {
	if group == "" {
		return nil
	}
	return strings.Split(group, ",")
}

// sortItems: score high first, then the place (stable across runs).
func sortItems(list []Item) {
	sort.SliceStable(list, func(i, j int) bool {
		if list[i].Score != list[j].Score {
			return list[i].Score > list[j].Score
		}
		return list[i].key() < list[j].key()
	})
}

// pick takes the best remaining item of each source in turn, skipping code
// spans that overlap one already taken, then orders the result by score.
func pick(bySource map[string][]Item, limit int, taken []Item) []Item {
	out := []Item{}
	seen := map[string]bool{}
	for _, it := range taken {
		seen[it.key()] = true
		if k := copyKey(it); k != "" {
			seen[k] = true
		}
	}
	next := map[string]int{}
	for len(out) < limit {
		progressed := false
		for _, src := range sourceOrder {
			list := bySource[src]
			for next[src] < len(list) {
				it := list[next[src]]
				next[src]++
				ck := copyKey(it)
				if seen[it.key()] || (ck != "" && seen[ck]) || overlapsAny(it, out) || overlapsAny(it, taken) {
					continue
				}
				seen[it.key()] = true
				if ck != "" {
					seen[ck] = true
				}
				out = append(out, it)
				progressed = true
				break
			}
			if len(out) >= limit {
				break
			}
		}
		if !progressed {
			break
		}
	}
	sortItems(out)
	return out
}

// keepInScope drops the code of repositories outside scope: "수금" names the
// clinic's desk, not the CRM's subscription billing that shares its words
// (payment, billing), nor a design system's payment input. A list left with
// nothing in scope keeps what it had. Items without a repository stay.
func keepInScope(bySource map[string][]Item, scope map[string]bool) {
	if len(scope) == 0 {
		return
	}
	for src, list := range bySource {
		if src == SourceMeaning {
			// the screen showing a server's flow is often another repository's
			continue
		}
		in := []Item{}
		for _, it := range list {
			if repo := it.Evidence.Locator.Repo; repo == "" || it.Evidence.Kind != evidence.KindCodeSpan || scope[repo] {
				in = append(in, it)
			}
		}
		if len(in) > 0 {
			bySource[src] = in
		}
	}
}

// copyKey names a span of a shared submodule the same in every repository
// that pins it: a design system copied into three frontends, utilities pinned
// at two commits, is one place (its symbol, else its lines).
func copyKey(it Item) string {
	ev := it.Evidence
	if ev.Kind != evidence.KindCodeSpan {
		return ""
	}
	i := strings.LastIndex(ev.Locator.Path, "submodules/")
	if i < 0 {
		return ""
	}
	if ev.Locator.Symbol != "" {
		_, sym, _ := strings.Cut(ev.Locator.Symbol, "#")
		return "copy:" + ev.Locator.Path[i:] + "#" + sym
	}
	return fmt.Sprintf("copy:%s:%d-%d", ev.Locator.Path[i:], ev.Locator.StartLine, ev.Locator.EndLine)
}

// overlapsAny: the span adds nothing to one already taken (it lies inside it).
// A wider window around a short card span is kept: it shows what the card's
// lines sit in.
func overlapsAny(it Item, taken []Item) bool {
	a := it.Evidence
	if a.Kind != evidence.KindCodeSpan {
		return false
	}
	for _, t := range taken {
		b := t.Evidence
		if b.Kind == evidence.KindCodeSpan && b.Locator.SnapshotID == a.Locator.SnapshotID && b.Locator.Path == a.Locator.Path &&
			a.Locator.StartLine >= b.Locator.StartLine && a.Locator.EndLine <= b.Locator.EndLine {
			return true
		}
	}
	return false
}

// hashItems fingerprints the set of places (order-free), for reproducibility checks.
func hashItems(items []Item) string {
	keys := make([]string, len(items))
	for i, it := range items {
		keys[i] = it.key()
	}
	sort.Strings(keys)
	sum := sha256.Sum256([]byte(strings.Join(keys, "\n")))
	return hex.EncodeToString(sum[:8])
}

// Find returns the pack item cited as ref.
func (p Pack) Find(ref string) (Item, bool) {
	for _, it := range p.Items {
		if it.Ref == ref {
			return it, true
		}
	}
	return Item{}, false
}

// meaningful counts the concepts that can name code: identifiers and words
// the dictionary maps to code names. Korean predicates the question carries
// ("정해지고", "없으면") stay concepts but do not raise the match bar.
func meaningful(concepts []Concept) int {
	n := 0
	for _, c := range concepts {
		if c.Ident || len(c.Terms) > 1 {
			n++
		}
	}
	return max(n, 1)
}
