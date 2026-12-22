// Package story writes the week's release notes (narrate_outputs L13): for
// every item of a changes.WeekNote what it did until now, what it does after
// the change and what to fix or check, and a few sentences on the whole
// week. Every part is checked against the code it cites (verify.Check) and
// dropped when it names what the evidence does not hold.
package story

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/forgen-team/atlas/internal/changes"
	"github.com/forgen-team/atlas/internal/egress"
	"github.com/forgen-team/atlas/internal/id"
	"github.com/forgen-team/atlas/internal/llm"
	"github.com/forgen-team/atlas/internal/outlang"
	"github.com/forgen-team/atlas/internal/verify"
)

const (
	// Point is the usage point of the week's notes.
	Point = llm.L13
	// PromptVersion changes every stored story's hash when the prompts change.
	PromptVersion = "week-7"
	// BatchItems is how many items one call narrates.
	BatchItems = 12
	// MaxCalls bounds the calls one week makes per run (item batches and
	// the summary); items left wait for the next collection.
	MaxCalls = 12

	batchBytes  = 60000 // of one call's evidence
	summaryMax  = 4     // sentences of the week's summary
	summaryRefs = 8     // code places one summary sentence lists
	partRunes   = 500   // of one kept part
	maxTokens   = 6000
)

// Target is the narrate_outputs target of a week (its Monday).
func Target(start string) string { return "changes-week:" + start }

const itemSystem = `Speak only from the given evidence (E1..En: numbered code lines of the repositories, changed lines, and facts of the change log).
Task: write the release notes of one week of code changes for the developer who must decide what to fix and check. Each item (I1 …) is one change of the week:
- missed: a contract (API route, table, column or exported name) was removed or renamed, and places in the newest code still use the old one.
- unchecked: such a contract changed, but the places that used it could not be looked at.
- added / changed / removed: a feature (a business-named set of screens and APIs) was added, changed or removed.
- settled: such a contract changed, and every place that used it was changed with it.
For every item write four parts:
- title: one sentence a reader of release notes understands without the code — what changed for the people who use it (the screen, the API caller, the operator) and why, taking the why from the commit messages and the feature's purpose when the evidence has them. Name the business thing, not the code identifier, unless only the identifier says it.
- now: {now_style} how it behaved until this change — what the code did, which places relied on it. Leave it empty for an added feature: it did not exist.
- then: how it behaves after this change — what those places now get or do, what the user meets.
- todo: the next step, concrete enough to start without reading anything else: a place and an action at it. Write the place as the file name and line of a cited evidence (` + "`file.ts:12`" + `). For missed, what to change there: the old use and, when the evidence shows it, what replaces it. For the others, a place that uses the changed code (evidence labelled as using it) and what it now receives, sends or must handle there, or a case to run taken from the code (an input or condition and the result the code gives for it). A step with no place, or that only asks to check that something still works, is not a todo: leave it empty.
The parts after the title say the detail the title rests on: the concrete before and after, the example the code shows (a value, a condition, a call), and what to check or change. Never restate the title in other words: each part adds what the title does not say; leave a part empty when it would only repeat the title.
Say the actual behaviour the code shows (a call to a route that no longer exists, a column no longer read, a screen showing something else). Never use verdict words such as "no impact", "breaking", "safe" or "affected".
Evidence is labelled with when its code is from: code before the change or before a removal shows what was there then, not what remains — never say such lines are still there; only places labelled as still using the old one remain.
Each part cites at least one evidence id listed under its own item, and only those. Write code identifiers, routes and paths in backticks exactly as the evidence writes them. Do not invent names, numbers, paths or behaviour the evidence does not show; leave a part empty instead.
{language}
Output: one object of this JSON schema, an entry for each item.
{"items":[{"id":"I1","title":{"text":"…","evidenceIds":["E1"]},"now":{"text":"…","evidenceIds":["E1"]},"then":{"text":"…","evidenceIds":["E2"]},"todo":{"text":"…","evidenceIds":["E3"]}}]}`

const summarySystem = `Speak only from the given evidence (E1: the week's counts; E2..En: the checked notes of the week's items).
Task: write the highlights of one week's release notes for a developer in 2 to 5 sentences: first what needs attention (places that still use a removed or renamed contract, changes whose users could not be checked), then the week's main themes — group the changed features by what they serve (say "the challenge sign-up flow was reworked: …") rather than listing them — with why, from the items' titles. Leave plain counts out; the page shows them.
- {sentence_style}
- Each sentence cites the evidence ids it rests on. Write code identifiers, routes and paths in backticks exactly as the evidence writes them. Do not invent names or numbers.
- Never use verdict words such as "no impact", "breaking" or "safe"; say what happens.
{language}
Output JSON: {"summary":[{"text":"…","evidenceIds":["E2"]}]}`

var frags = []string{
	"now_style", "one or two plain sentences each", "각 부분은 해요체 문장 1~2개로",
	"sentence_style", "Plain sentences.", "해요체 문장으로 쓴다.",
}

// saved is the stored result: the story and what each part was made from.
type saved struct {
	changes.Story
	// Hashes: item key → the input its narration was made from (a failed
	// try is kept too, so the same input is not sent again).
	Hashes      map[string]string `json:"hashes"`
	SummaryHash string            `json:"summaryHash,omitempty"`
	// Facts is the hash of what the story was told from without the prompt
	// version: a new prompt does not make an old week's story stale.
	Facts string `json:"facts,omitempty"`
}

// Result counts one NarrateWeek.
type Result struct {
	Week     string `json:"week"`
	Skipped  string `json:"skipped,omitempty"` // disabled
	Calls    int    `json:"calls"`
	Items    int    `json:"items"`    // narrated now
	Kept     int    `json:"kept"`     // parts kept now
	Dropped  int    `json:"dropped"`  // parts dropped now
	Pending  int    `json:"pending"`  // items left for the next run
	UpToDate bool   `json:"upToDate"` // nothing to send
}

// factsHash is the week's input: the note without its story and the time
// it was judged, with the prompt version, model and language.
func factsHash(n changes.WeekNote, model string, l outlang.Lang) (string, error) {
	n.Story, n.JudgedAt = nil, ""
	raw, err := json.Marshal(n)
	if err != nil {
		return "", err
	}
	return hashOf(PromptVersion, string(Point), model, string(l), string(raw)), nil
}

// factsOnly is factsHash without the prompt version (saved.Facts).
func factsOnly(n changes.WeekNote, model string, l outlang.Lang) (string, error) {
	n.Story, n.JudgedAt = nil, ""
	raw, err := json.Marshal(n)
	if err != nil {
		return "", err
	}
	return hashOf(string(Point), model, string(l), string(raw)), nil
}

// oldPrompts are the prompt versions stories were saved with before
// saved.Facts: such a story is stale only when its facts changed.
var oldPrompts = []string{"week-6"}

// staleStory: the facts, the model or the language changed since s was told.
func staleStory(s *saved, stored string, n changes.WeekNote, model string, l outlang.Lang) (bool, error) {
	if s.Facts != "" {
		f, err := factsOnly(n, model, l)
		return s.Facts != f, err
	}
	h, err := factsHash(n, model, l)
	if err != nil || stored == h {
		return false, err
	}
	n.Story, n.JudgedAt = nil, ""
	raw, err := json.Marshal(n)
	if err != nil {
		return false, err
	}
	for _, v := range oldPrompts {
		if stored == hashOf(v, string(Point), model, string(l), string(raw)) {
			return false, nil
		}
	}
	return true, nil
}

func hashOf(parts ...string) string {
	sum := sha256.Sum256([]byte(strings.Join(parts, "\x00")))
	return hex.EncodeToString(sum[:])
}

func load(ctx context.Context, db *sql.DB, start string) (*saved, string, error) {
	var hash, result string
	err := db.QueryRowContext(ctx, `SELECT input_hash, result_json FROM narrate_outputs WHERE point = ? AND target_id = ? AND state = 'done'`,
		string(Point), Target(start)).Scan(&hash, &result)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, "", nil
	}
	if err != nil {
		return nil, "", fmt.Errorf("week story %s: %w", start, err)
	}
	var s saved
	if err := json.Unmarshal([]byte(result), &s); err != nil {
		return nil, "", fmt.Errorf("week story %s: %w", start, err)
	}
	return &s, hash, nil
}

func save(ctx context.Context, db *sql.DB, start, hash, model string, s saved, calls []string, kept, dropped int) error {
	result, err := json.Marshal(s)
	if err != nil {
		return err
	}
	ids, err := json.Marshal(append([]string{}, calls...))
	if err != nil {
		return err
	}
	_, err = db.ExecContext(ctx, `INSERT INTO narrate_outputs (point, target_id, input_hash, model, state, result_json, call_ids_json, kept, dropped, updated_at)
		VALUES (?, ?, ?, ?, 'done', ?, ?, ?, ?, ?) ON CONFLICT (point, target_id) DO UPDATE SET input_hash = excluded.input_hash, model = excluded.model,
		state = excluded.state, result_json = excluded.result_json, call_ids_json = excluded.call_ids_json, kept = excluded.kept,
		dropped = excluded.dropped, error = NULL, updated_at = excluded.updated_at`,
		string(Point), Target(start), hash, model, string(result), string(ids), kept, dropped, id.Now())
	if err != nil {
		return fmt.Errorf("save week story: %w", err)
	}
	return nil
}

// now is the clock of the week rules (tests move it).
var now = time.Now

// weekEnd is when the week starting on start (YYYY-MM-DD, a Monday) ends in loc.
func weekEnd(start string, loc *time.Location) (time.Time, error) {
	d, err := time.ParseInLocation("2006-01-02", start, loc)
	if err != nil {
		return time.Time{}, fmt.Errorf("week %q: %w", start, err)
	}
	return d.AddDate(0, 0, 7), nil
}

// final: the story was written once the week was over, with no item left
// for a later run — the week is told and is not told again.
func final(s *saved, end time.Time) bool {
	if s == nil || len(s.Waiting) > 0 {
		return false
	}
	at, err := time.Parse(time.RFC3339Nano, s.BuiltAt)
	return err == nil && !at.Before(end)
}

// AttachStory puts the stored story of n's week on n; Stale when the week's
// facts, the model or the language changed since it was written. A week is
// told once it is over: a week still going (Ongoing) and a story written
// before its week ended show no story.
func AttachStory(ctx context.Context, db *sql.DB, loc *time.Location, n *changes.WeekNote) error {
	end, err := weekEnd(n.Start, loc)
	if err != nil {
		return err
	}
	if now().Before(end) {
		n.Ongoing = true
		return nil
	}
	s, stored, err := load(ctx, db, n.Start)
	if err != nil || s == nil {
		return err
	}
	if at, err := time.Parse(time.RFC3339Nano, s.BuiltAt); err != nil || at.Before(end) {
		return nil
	}
	if len(s.Summary) == 0 && len(s.Items) == 0 {
		return nil
	}
	settings, err := egress.Load(ctx, db)
	if err != nil {
		return err
	}
	lang, err := outlang.Load(ctx, db)
	if err != nil {
		return err
	}
	stale, err := staleStory(s, stored, *n, settings.Model(Point), lang)
	if err != nil {
		return err
	}
	st := s.Story
	st.Stale = stale
	if st.Summary == nil {
		st.Summary = []changes.StoryLine{}
	}
	if st.Items == nil {
		st.Items = map[string]changes.StoryItem{}
	}
	trimHeads(&st)
	keys, names := noteKeys(*n)
	sameAs(&st, keys, names)
	n.Story = &st
	return nil
}

// sameShare is how much of two items' before / after / todo (as character
// trigrams) must be shared for the later to point at the earlier.
const sameShare = 0.6

// noteKeys are the keys of n in the order the page shows them, with the
// name each is shown under.
func noteKeys(n changes.WeekNote) ([]string, map[string]string) {
	var keys []string
	names := map[string]string{}
	add := func(key, name string) {
		keys = append(keys, key)
		names[key] = name
	}
	for _, l := range [][]changes.NoteBreak{n.Missed, n.Unchecked} {
		for _, b := range l {
			add(b.Key, b.Name)
		}
	}
	for _, l := range [][]changes.NoteFeature{n.Added, n.Removed, n.Changed} {
		for _, f := range l {
			add(f.Key, f.Name)
		}
	}
	for _, b := range n.Settled {
		add(b.Key, b.Name)
	}
	return keys, names
}

// sameAs keeps only the title of an item whose before / after / todo repeat
// an earlier item's (sibling names removed by one commit, features sharing
// one changed file) and points it at that item.
func sameAs(st *changes.Story, order []string, names map[string]string) {
	type told struct {
		key   string
		grams map[string]bool
	}
	var seen []told
	for _, k := range order {
		si, ok := st.Items[k]
		if !ok || si.Same != "" {
			continue
		}
		g := trigrams(si.Now + "\n" + si.Then + "\n" + si.Todo)
		if len(g) == 0 {
			continue
		}
		same := ""
		for _, t := range seen {
			if share(g, t.grams) >= sameShare {
				same = t.key
				break
			}
		}
		if same == "" {
			seen = append(seen, told{k, g})
			continue
		}
		si.Now, si.Then, si.Todo, si.Same, si.SameName = "", "", "", same, names[same]
		st.Items[k] = si
	}
}

func trigrams(s string) map[string]bool {
	r := []rune(strings.Join(strings.Fields(s), " "))
	out := map[string]bool{}
	for i := 0; i+3 <= len(r); i++ {
		out[string(r[i:i+3])] = true
	}
	return out
}

// share is |a∩b| / |a∪b|.
func share(a, b map[string]bool) float64 {
	both := 0
	for g := range a {
		if b[g] {
			both++
		}
	}
	all := len(a) + len(b) - both
	if all == 0 {
		return 0
	}
	return float64(both) / float64(all)
}

// trimHeads drops the head line from quotes kept before it was dropped on
// save (week-6 stories written by an earlier build).
func trimHeads(st *changes.Story) {
	trim := func(refs []changes.StoryRef) {
		for i := range refs {
			refs[i].Quote = withoutHead(refs[i].Quote)
			refs[i].Role = shortPlace(withoutPlace(refs[i].Role), refs[i].File)
		}
	}
	for _, l := range st.Summary {
		trim(l.Refs)
	}
	for _, it := range st.Items {
		trim(it.Refs)
	}
}

// NarrateWeek writes (or brings up to date) the story of the week starting
// on start: items whose input is unchanged keep their parts, the rest are
// sent BatchItems at a time, then the summary — at most MaxCalls calls.
// Nothing is sent when the point is off (Skipped) or the stored story was
// made from these very facts. changes.ErrNotFound when the week has no row.
func NarrateWeek(ctx context.Context, db *sql.DB, client *egress.Client, loc *time.Location, start string) (Result, error) {
	res := Result{Week: start}
	settings, err := egress.Load(ctx, db)
	if err != nil {
		return res, err
	}
	if !settings.Enabled(Point) {
		res.Skipped = "disabled"
		return res, nil
	}
	n, err := changes.Note(ctx, db, loc, start)
	if err != nil {
		return res, err
	}
	res.Week = n.Start
	lang, err := outlang.Load(ctx, db)
	if err != nil {
		return res, err
	}
	model := settings.Model(Point)
	facts, err := factsHash(n, model, lang)
	if err != nil {
		return res, err
	}
	prev, prevHash, err := load(ctx, db, n.Start)
	if err != nil {
		return res, err
	}
	if prev != nil && prevHash == facts && len(prev.Waiting) == 0 && prev.SummaryHash != "" {
		res.UpToDate = true
		return res, nil
	}
	list, err := items(ctx, newSnaps(db), n, lang)
	if err != nil {
		return res, err
	}
	out := saved{Story: changes.Story{Model: model, Summary: []changes.StoryLine{}, Items: map[string]changes.StoryItem{}}, Hashes: map[string]string{}}
	if out.Facts, err = factsOnly(n, model, lang); err != nil {
		return res, err
	}
	var todo []item
	hashes := map[string]string{}
	for _, it := range list {
		h := itemHash(it, model, lang)
		hashes[it.key] = h
		if prev != nil && prev.Hashes[it.key] == h {
			out.Hashes[it.key] = h
			if si, ok := prev.Items[it.key]; ok {
				out.Items[it.key] = si
			}
			continue
		}
		todo = append(todo, it)
	}
	var calls []string
	var stop error
	for len(todo) > 0 && res.Calls < MaxCalls-1 {
		batch := todo[:min(len(todo), BatchItems)]
		got, callID, kept, dropped, err := narrateBatch(ctx, db, client, lang, batch)
		if callID != "" {
			calls = append(calls, callID)
		}
		if err != nil {
			stop = err
			break
		}
		res.Calls++
		for _, it := range batch {
			out.Hashes[it.key] = hashes[it.key]
			if si, ok := got[it.key]; ok {
				out.Items[it.key] = si
			}
		}
		res.Items += len(batch)
		res.Kept += kept
		res.Dropped += dropped
		todo = todo[len(batch):]
	}
	for _, it := range todo {
		out.Waiting = append(out.Waiting, it.key)
	}
	res.Pending = len(todo)
	if prev != nil {
		out.Summary = prev.Summary // kept until it is written again
	}
	if stop == nil {
		in := summaryInput(n, list, out.Items, lang)
		sh := hashOf(PromptVersion, model, string(lang), summarySystemFor(lang), in.text)
		switch {
		case prev != nil && prev.SummaryHash == sh:
			out.SummaryHash = sh
		case len(in.refs) <= 1: // nothing narrated to sum up
			out.Summary, out.SummaryHash = []changes.StoryLine{}, sh
		case res.Calls < MaxCalls:
			lines, callID, err := narrateSummary(ctx, db, client, lang, in)
			if callID != "" {
				calls = append(calls, callID)
			}
			if err != nil {
				stop = err
				break
			}
			res.Calls++
			out.Summary, out.SummaryHash = lines, sh
		}
	}
	if res.Calls == 0 && stop != nil {
		return res, stop // nothing new to keep
	}
	out.BuiltAt = id.Time(now())
	if err := save(ctx, db, n.Start, facts, model, out, calls, res.Kept, res.Dropped); err != nil {
		return res, errors.Join(stop, err)
	}
	return res, stop
}

// itemHash is what an item's narration was made from: its facts and the
// code it shows, with the prompt, model and language.
func itemHash(it item, model string, l outlang.Lang) string {
	parts := []string{PromptVersion, model, string(l), itemSystemFor(l), it.section, it.key, it.head}
	for _, p := range it.pieces {
		parts = append(parts, p.role, p.ev.Quote, egress.Label(p.ev))
	}
	return hashOf(parts...)
}

func itemSystemFor(l outlang.Lang) string    { return l.Fill(itemSystem, frags...) }
func summarySystemFor(l outlang.Lang) string { return l.Fill(summarySystem, frags...) }

type sentence struct {
	Text        string   `json:"text"`
	EvidenceIDs []string `json:"evidenceIds"`
}

type itemOut struct {
	ID    string    `json:"id"`
	Title *sentence `json:"title"`
	Now   *sentence `json:"now"`
	Then  *sentence `json:"then"`
	Todo  *sentence `json:"todo"`
}

type batchOut struct {
	Items []itemOut `json:"items"`
}

// narrateBatch sends one batch and checks every part against the batch's
// pack, each item only against its own evidence. An answer that is not the
// schema keeps nothing (the items are not tried again at the same input).
func narrateBatch(ctx context.Context, db *sql.DB, client *egress.Client, l outlang.Lang, batch []item) (map[string]changes.StoryItem, string, int, int, error) {
	var pack verify.Pack
	refOf := map[string]changes.StoryRef{}
	allowed := map[string][]string{}
	var b strings.Builder
	left := batchBytes
	for i, it := range batch {
		tag := fmt.Sprintf("I%d", i+1)
		fmt.Fprintf(&b, "%s [%s] %s\n", tag, it.section, it.head)
		var listed []string
		for _, p := range it.pieces {
			if len(p.ev.Quote) > left && len(listed) > 0 {
				continue
			}
			left -= len(p.ev.Quote)
			ref := pack.Add(p.ev)
			refOf[ref] = withQuote(p)
			allowed[tag] = append(allowed[tag], ref)
			listed = append(listed, fmt.Sprintf("%s (%s)", ref, p.role))
		}
		fmt.Fprintf(&b, l.Pick("  evidence: %s\n", "  근거: %s\n"), strings.Join(listed, "; "))
	}
	user := b.String() + "\n" + l.Pick("Evidence:\n", "근거:\n") + pack.Format()
	req := egress.Request{Request: llm.Request{Point: Point, System: itemSystemFor(l), User: user, JSON: true, MaxTokens: maxTokens}}
	r, err := client.Complete(ctx, req)
	if err != nil {
		return nil, r.Call.ID, 0, 0, err
	}
	out := map[string]changes.StoryItem{}
	parsed, perr := llm.DecodeJSON[batchOut](r.Text)
	if perr != nil {
		return out, r.Call.ID, 0, 0, nil
	}
	kept, dropped := 0, 0
	var logs []verify.TargetLog
	for _, o := range parsed.Items {
		tag := strings.ToUpper(strings.TrimSpace(o.ID))
		var it *item
		var i int
		if _, err := fmt.Sscanf(tag, "I%d", &i); err == nil && i >= 1 && i <= len(batch) {
			it = &batch[i-1]
		}
		if it == nil {
			continue
		}
		si := changes.StoryItem{Refs: []changes.StoryRef{}}
		var cited []changes.StoryRef
		for _, part := range []struct {
			field string
			in    *sentence
			dst   *string
		}{{"title", o.Title, &si.Title}, {"now", o.Now, &si.Now}, {"then", o.Then, &si.Then}, {"todo", o.Todo, &si.Todo}} {
			if part.in == nil || strings.TrimSpace(part.in.Text) == "" {
				continue
			}
			if part.dst == &si.Now && it.section == SectionAdded {
				continue // an added feature had no behaviour before
			}
			res, err := verify.Check(ctx, db, &pack, []verify.Sentence{{Text: part.in.Text, EvidenceIDs: part.in.EvidenceIDs}}, verify.Options{Allowed: allowed[tag]})
			if err != nil {
				return nil, r.Call.ID, kept, dropped, err
			}
			logs = append(logs, verify.TargetLog{Target: it.key, Field: part.field, Log: res.Log})
			if len(res.Kept) != 1 {
				dropped++
				continue
			}
			kept++
			*part.dst = clip(res.Kept[0].Text, partRunes)
			for _, ref := range res.Kept[0].Refs {
				if sr, ok := refOf[ref]; ok {
					cited = append(cited, sr)
				}
			}
		}
		si.Refs = refList(cited, len(cited))
		if si.Title != "" || si.Now != "" || si.Then != "" || si.Todo != "" {
			out[it.key] = si
		}
	}
	if err := verify.Record(ctx, db, r.Call.ID, logs); err != nil {
		return nil, r.Call.ID, kept, dropped, err
	}
	return out, r.Call.ID, kept, dropped, nil
}

// summaryIn is the summary's pack: E1 the counts, then one per narrated item.
type summaryIn struct {
	pack verify.Pack
	refs map[string][]changes.StoryRef
	text string
}

func summaryInput(n changes.WeekNote, list []item, got map[string]changes.StoryItem, l outlang.Lang) *summaryIn {
	in := &summaryIn{refs: map[string][]changes.StoryRef{}}
	var repos []string
	for _, r := range n.Repos {
		repos = append(repos, fmt.Sprintf("%s (%d)", r.Repo, r.Commits))
	}
	settled, unused := 0, 0
	for _, b := range n.Settled {
		if len(b.Users)+b.MoreUsers == 0 {
			unused++
		} else {
			settled++
		}
	}
	counts := fmt.Sprintf(l.Pick("week %s – %s · %d commits in %s · still used somewhere: %d · users not checked: %d · features added: %d, changed: %d, removed: %d, renamed: %d · contracts changed with every user: %d · contracts changed that nothing used: %d",
		"%s ~ %s 주 · 커밋 %d개 (%s) · 아직 옛것을 쓰는 곳이 있음: %d · 쓰던 곳 확인 못 함: %d · 기능 추가 %d, 변경 %d, 삭제 %d, 이름 바뀜 %d · 쓰던 곳이 모두 함께 고쳐진 계약 변경: %d · 쓰던 곳이 없던 계약 변경: %d"),
		n.Start, n.End, n.Commits, strings.Join(repos, ", "), len(n.Missed), len(n.Unchecked), len(n.Added), len(n.Changed), len(n.Removed), len(n.Renamed), settled, unused)
	ref := in.pack.Add(metric(counts, changes.StoryRef{}).ev)
	in.refs[ref] = nil
	for _, it := range list {
		si, ok := got[it.key]
		if !ok {
			continue
		}
		var b strings.Builder
		fmt.Fprintf(&b, "[%s] %s", it.section, it.head)
		for _, p := range []struct{ name, text string }{{"title", si.Title}, {"now", si.Now}, {"then", si.Then}, {"todo", si.Todo}} {
			if p.text != "" {
				fmt.Fprintf(&b, "\n%s: %s", p.name, p.text)
			}
		}
		r := in.pack.Add(metric(b.String(), changes.StoryRef{}).ev)
		in.refs[r] = si.Refs
	}
	in.text = in.pack.Format()
	return in
}

type summaryOut struct {
	Summary []sentence `json:"summary"`
}

func narrateSummary(ctx context.Context, db *sql.DB, client *egress.Client, l outlang.Lang, in *summaryIn) ([]changes.StoryLine, string, error) {
	req := egress.Request{Request: llm.Request{Point: Point, System: summarySystemFor(l), User: in.text, JSON: true, MaxTokens: 1500}}
	r, err := client.Complete(ctx, req)
	if err != nil {
		return nil, r.Call.ID, err
	}
	lines := []changes.StoryLine{}
	parsed, perr := llm.DecodeJSON[summaryOut](r.Text)
	if perr != nil {
		return lines, r.Call.ID, nil
	}
	var sents []verify.Sentence
	for _, s := range parsed.Summary {
		sents = append(sents, verify.Sentence{Text: s.Text, EvidenceIDs: s.EvidenceIDs})
	}
	res, err := verify.Check(ctx, db, &in.pack, sents, verify.Options{})
	if err != nil {
		return nil, r.Call.ID, err
	}
	if err := verify.Record(ctx, db, r.Call.ID, []verify.TargetLog{{Target: "summary", Log: res.Log}}); err != nil {
		return nil, r.Call.ID, err
	}
	for _, k := range res.Kept {
		if len(lines) == summaryMax {
			break
		}
		var cited []changes.StoryRef
		for _, ref := range k.Refs {
			cited = append(cited, in.refs[ref]...)
		}
		lines = append(lines, changes.StoryLine{Text: clip(k.Text, partRunes), Refs: refList(cited, summaryRefs)})
	}
	return lines, r.Call.ID, nil
}

// refList is refs once each, at most most of them: places without a line
// (a file named by the change log's facts) only when nothing else points
// into the same file, and nothing without a file.
func refList(refs []changes.StoryRef, most int) []changes.StoryRef {
	lined := map[string]bool{}
	for _, r := range refs {
		if r.Line > 0 {
			lined[r.File] = true
		}
	}
	out := []changes.StoryRef{}
	seen := map[[3]string]bool{}
	for _, r := range refs {
		at := [3]string{r.File, strconv.Itoa(r.Line), strconv.Itoa(r.EndLine)}
		if r.File == "" || r.Line <= 0 && lined[r.File] || seen[at] || len(out) >= most {
			continue
		}
		seen[at] = true
		out = append(out, r)
	}
	return out
}

// quoteRunes bounds the code kept with one reference.
const quoteRunes = 3000

// withQuote is the piece's place with the code it showed the model, so the
// reader opens the same lines the sentence was written from.
func withQuote(p piece) changes.StoryRef {
	if p.show != nil {
		return withQuote(*p.show)
	}
	r := p.ref
	if r.File == "" {
		return r
	}
	r.Quote = clip(withoutHead(p.ev.Quote), quoteRunes)
	r.Role = shortPlace(withoutPlace(p.role), r.File)
	return r
}

// shortPlace names the file by its base name inside a role ("새로 생긴
// repo:src/a/b.ts 의 앞부분" → "새로 생긴 b.ts 의 앞부분"): the full path is
// under it in the drawer.
func shortPlace(role, file string) string {
	if file == "" {
		return role
	}
	return strings.ReplaceAll(role, file, file[strings.LastIndexAny(file, "/:")+1:])
}

// withoutPlace drops the ": <repo:path>:<line>" a role ends with for the
// model: the drawer shows the place under it already.
func withoutPlace(role string) string {
	i := strings.LastIndex(role, ": ")
	if i < 0 {
		return role
	}
	place := role[i+2:]
	j := strings.LastIndexByte(place, ':')
	if j <= 0 || strings.ContainsAny(place, " \t") {
		return role
	}
	if _, err := strconv.Atoi(place[j+1:]); err != nil {
		return role
	}
	return role[:i]
}

// withoutHead drops the "[what · file]" line the model reads before the
// code: the drawer already shows the place and Role.
func withoutHead(q string) string {
	q = strings.TrimSpace(q)
	if strings.HasPrefix(q, "[") {
		if i := strings.IndexByte(q, '\n'); i > 0 {
			return q[i+1:]
		}
	}
	return q
}

func clip(s string, n int) string {
	s = strings.TrimSpace(s)
	if r := []rune(s); len(r) > n {
		return string(r[:n]) + "…"
	}
	return s
}

// NarrateRecent tells the newest week that is over, once (Monday's
// collection, or the first one after it): nothing while the week goes on,
// nothing more once its story is final — the notes do not move day by day.
// A run cut short by the call limit goes on at the next collection.
func NarrateRecent(ctx context.Context, db *sql.DB, client *egress.Client, loc *time.Location) ([]Result, error) {
	weeks, _, err := changes.Weeks(ctx, db, loc, "")
	if err != nil {
		return nil, err
	}
	starts := make([]string, 0, len(weeks))
	for _, w := range weeks {
		starts = append(starts, w.Start)
	}
	sort.Sort(sort.Reverse(sort.StringSlice(starts)))
	for _, start := range starts {
		end, err := weekEnd(start, loc)
		if err != nil {
			return nil, err
		}
		if now().Before(end) {
			continue // still going
		}
		prev, _, err := load(ctx, db, start)
		if err != nil {
			return nil, err
		}
		if final(prev, end) {
			return []Result{{Week: start, UpToDate: true}}, nil
		}
		r, err := NarrateWeek(ctx, db, client, loc, start)
		if errors.Is(err, changes.ErrNotFound) {
			return nil, nil
		}
		if err != nil {
			return []Result{r}, fmt.Errorf("week %s: %w", start, err)
		}
		return []Result{r}, nil
	}
	return nil, nil
}
