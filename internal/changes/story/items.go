package story

import (
	"context"
	"fmt"
	"regexp"
	"strings"

	"github.com/forgen-team/atlas/internal/changes"
	"github.com/forgen-team/atlas/internal/evidence"
	"github.com/forgen-team/atlas/internal/outlang"
)

// Item sections, in the order the notes read (what to look at first).
const (
	SectionMissed    = "missed"
	SectionUnchecked = "unchecked"
	SectionAdded     = "added"
	SectionChanged   = "changed"
	SectionRemoved   = "removed"
	SectionSettled   = "settled"
)

// How much evidence one item carries.
const (
	itemEvidenceMax = 9 // pieces of one item
	itemUsersMax    = 4 // users of a breaking change, still ones first
	partSymbolsMax  = 2 // changed symbols of one repository of a feature
	partReachesMax  = 2 // places using a changed feature, per repository
	partFilesMax    = 2 // files shown of an added or removed feature, per repository
	headLines       = 16
)

// piece is one evidence of an item and where it points the reader.
type piece struct {
	ev   evidence.Evidence
	ref  changes.StoryRef
	role string // what it is to the item, shown next to its id
	// show is the code the reader opens for a piece that is not code itself
	// (the change log's facts of a file): code of the same place.
	show *piece
}

// item is one key of the week with the facts the model writes it from.
type item struct {
	key, section string
	head         string // the facts, one or two lines
	pieces       []piece
}

func (it *item) add(p piece, role string) {
	if len(it.pieces) >= itemEvidenceMax {
		return
	}
	p.role = role
	it.pieces = append(it.pieces, p)
}

// metric is evidence of facts atlas worked out (no code location to re-check).
func metric(quote string, ref changes.StoryRef) piece {
	repo, path := splitFile(ref.File)
	return piece{ev: evidence.Evidence{Kind: evidence.KindMetric, Quote: quote, DerivedFrom: "static", State: evidence.StateLive,
		Locator: evidence.Locator{Repo: repo, Path: path}}, ref: ref}
}

// lendCode gives every piece that is not code but names a file (the change
// log's facts, a place atlas could not read) the code the reader opens for
// it: a code piece of the item at the same place (holding its line when it
// has one), else the newest code at its line.
func (it *item) lendCode(ctx context.Context, s *snaps, l outlang.Lang) error {
	for i := range it.pieces {
		p := &it.pieces[i]
		if p.ref.File == "" || isCode(p.ev.Quote) {
			continue
		}
		if c := it.codeAt(p.ref); c != nil {
			show := *c
			p.show = &show
			continue
		}
		if p.ref.Line < 1 {
			continue
		}
		repo, path := splitFile(p.ref.File)
		snap, err := s.newestOf(ctx, repo)
		if err != nil {
			return err
		}
		c, ok, err := s.span(ctx, snap, repo, path, p.ref.Line, max(p.ref.EndLine, p.ref.Line), 0, "")
		if err != nil {
			return err
		}
		if ok {
			c.role = l.Pick("the code at this place now", "이 자리의 지금 코드")
			p.show = &c
		}
	}
	return nil
}

// codeAt is the item's code piece of ref's file, the one holding ref's line
// first.
func (it *item) codeAt(ref changes.StoryRef) *piece {
	var same *piece
	for i := range it.pieces {
		c := &it.pieces[i]
		if c.ref.File != ref.File || !isCode(c.ev.Quote) {
			continue
		}
		if ref.Line < 1 || ref.Line >= c.ref.Line && ref.Line <= max(c.ref.EndLine, c.ref.Line) ||
			c.ev.Kind == evidence.KindCodeSpan && ref.Line >= c.ev.Locator.StartLine && ref.Line <= c.ev.Locator.EndLine {
			return c
		}
		if same == nil {
			same = c
		}
	}
	return same
}

// isCode: the quote (after its head line) is numbered code lines ("12\t…")
// or changed lines ("-12\t…", "+13\t…", " 14\t…").
func isCode(q string) bool {
	q = withoutHead(q)
	if q == "" {
		return false
	}
	for _, line := range strings.Split(q, "\n") {
		if !reCodeLine.MatchString(line) {
			return false
		}
	}
	return true
}

var reCodeLine = regexp.MustCompile(`^[-+ ]?\d+\t`)

// items are the week's keys in reading order, each with its evidence.
func items(ctx context.Context, s *snaps, n changes.WeekNote, l outlang.Lang) ([]item, error) {
	s.weekOf(n)
	var out []item
	for _, sec := range []struct {
		name string
		list []changes.NoteBreak
	}{{SectionMissed, n.Missed}, {SectionUnchecked, n.Unchecked}} {
		for _, b := range sec.list {
			it, err := breakItem(ctx, s, sec.name, b, l)
			if err != nil {
				return nil, err
			}
			if err := it.lendCode(ctx, s, l); err != nil {
				return nil, err
			}
			out = append(out, it)
		}
	}
	for _, sec := range []struct {
		name string
		list []changes.NoteFeature
	}{{SectionAdded, n.Added}, {SectionRemoved, n.Removed}, {SectionChanged, n.Changed}} {
		for _, f := range sec.list {
			it, err := featureItem(ctx, s, sec.name, f, l)
			if err != nil {
				return nil, err
			}
			if err := it.lendCode(ctx, s, l); err != nil {
				return nil, err
			}
			out = append(out, it)
		}
	}
	for _, b := range n.Settled {
		if len(b.Users)+b.MoreUsers == 0 {
			continue // nothing used it: no behaviour to tell
		}
		it, err := breakItem(ctx, s, SectionSettled, b, l)
		if err != nil {
			return nil, err
		}
		if err := it.lendCode(ctx, s, l); err != nil {
			return nil, err
		}
		out = append(out, it)
	}
	return out, nil
}

func short(commit string) string {
	if len(commit) > 7 {
		return commit[:7]
	}
	return commit
}

// breakHead states a breaking change as the change log judged it.
func breakHead(section string, b changes.NoteBreak, l outlang.Lang) string {
	what := fmt.Sprintf("%s `%s` %s", b.Kind, b.Name, b.Change)
	if b.To != "" {
		what += fmt.Sprintf(l.Pick(" to `%s`", " → `%s`"), b.To)
	}
	at := b.File
	if b.Line > 0 {
		at += fmt.Sprintf(":%d", b.Line)
	}
	day := b.CommittedAt
	if len(day) > 10 {
		day = day[:10]
	}
	head := fmt.Sprintf(l.Pick("%s in %s (commit %s, %s), at %s.", "%s — %s (커밋 %s, %s), 위치 %s."),
		what, b.Repo, short(b.Commit), day, at)
	used := len(b.Users) + b.MoreUsers
	switch section {
	case SectionMissed:
		head += fmt.Sprintf(l.Pick(" %d places used it before; %d of them still use the old one in the newest code.",
			" 쓰던 곳 %d곳 중 %d곳이 최신 코드에서 아직 옛것을 씀."), used, b.Still)
	case SectionUnchecked:
		head += l.Pick(" The places that used it could not be checked (a snapshot was missing).", " 쓰던 곳을 확인하지 못함(스냅샷 없음).")
	case SectionSettled:
		head += fmt.Sprintf(l.Pick(" %d places used it before; every one was changed with it.", " 쓰던 곳 %d곳이 모두 함께 고쳐짐."), used)
	}
	return head
}

func breakItem(ctx context.Context, s *snaps, section string, b changes.NoteBreak, l outlang.Lang) (item, error) {
	it := item{key: b.Key, section: section, head: breakHead(section, b, l)}
	it.add(metric(it.head, changes.StoryRef{File: b.File, Line: b.Line}), l.Pick("the change log's facts", "변경 기록의 사실"))
	if _, path := splitFile(b.File); path != "" {
		addWhy(ctx, s, &it, b.Repo, []string{path}, l)
	}
	row, err := s.row(ctx, b.ChangeID)
	if err != nil {
		return it, err
	}
	repo, path := splitFile(b.File)
	if len(b.Was) > 0 {
		from, to := b.Was[0].Old, b.Was[len(b.Was)-1].Old
		p, ok, err := s.span(ctx, row.prev, repo, path, from, to+b.WasMore, from, b.Was[0].Text)
		if err != nil {
			return it, err
		}
		if !ok {
			p = metric(l.Pick("[code before the change] ", "[바뀌기 전 코드] ")+repo+"/"+path+"\n"+diffText(b.Was), changes.StoryRef{File: b.File, Line: from, EndLine: endOf(from, to)})
		}
		it.add(p, l.Pick("its code before the change", "바뀌기 전 코드"))
	}
	if len(b.Is) > 0 {
		from, to := b.Is[0].New, b.Is[len(b.Is)-1].New
		p, ok, err := s.span(ctx, row.now, repo, path, from, to, from, b.Is[0].Text)
		if err != nil {
			return it, err
		}
		if !ok {
			p = metric(l.Pick("[code after the change] ", "[바뀐 뒤 코드] ")+repo+"/"+path+"\n"+diffText(b.Is), changes.StoryRef{File: b.File, Line: from, EndLine: endOf(from, to)})
		}
		it.add(p, l.Pick("its code after the change", "바뀐 뒤 코드"))
	}
	// still users first: they are what the reader must fix
	users := append([]changes.User{}, b.Users...)
	ordered := make([]changes.User, 0, len(users))
	for _, u := range users {
		if u.Still {
			ordered = append(ordered, u)
		}
	}
	for _, u := range users {
		if !u.Still {
			ordered = append(ordered, u)
		}
	}
	for i, u := range ordered {
		if i >= itemUsersMax {
			break
		}
		p, role, err := userPiece(ctx, s, row, b.Repo, u, l)
		if err != nil {
			return it, err
		}
		it.add(p, role)
	}
	return it, nil
}

// userPiece is the code of a place that used a breaking change: in the
// newest code when it still uses it, else as it was before the change.
func userPiece(ctx context.Context, s *snaps, row rowSnap, changed string, u changes.User, l outlang.Lang) (piece, string, error) {
	repo, path := splitFile(u.File)
	var snap string
	var err error
	switch {
	case u.Still && repo == changed:
		snap = row.now
	case u.Still:
		snap, err = s.newestOf(ctx, repo)
	case repo == changed:
		snap = row.prev
	case row.now != "":
		snap, err = s.beforeOf(ctx, repo, row.now)
	}
	if err != nil {
		return piece{}, "", err
	}
	role := fmt.Sprintf(l.Pick("used it before the change, code before the change; no longer uses it now (%s): %s:%d", "바뀌기 전 코드에서 쓰던 곳, 지금은 쓰지 않음(%s): %s:%d"), u.Via, u.File, u.Line)
	if u.Still {
		role = fmt.Sprintf(l.Pick("still uses the old one now (%s): %s:%d", "지금도 옛것을 쓰는 곳(%s): %s:%d"), u.Via, u.File, u.Line)
	}
	p, ok, err := s.span(ctx, snap, repo, path, u.Line, u.Line, u.Line, u.Text)
	if err != nil {
		return piece{}, "", err
	}
	if !ok {
		quote := fmt.Sprintf("[%s] %s", role, u.File)
		if u.Symbol != "" {
			quote += "#" + u.Symbol
		}
		if u.Text != "" {
			quote += fmt.Sprintf("\n%d\t%s", u.Line, u.Text)
		}
		p = metric(quote, changes.StoryRef{File: u.File, Line: u.Line})
	}
	return p, role, nil
}

func featureVerb(section string, l outlang.Lang) string {
	switch section {
	case SectionAdded:
		return l.Pick("added", "추가됨")
	case SectionRemoved:
		return l.Pick("removed", "없어짐")
	}
	return l.Pick("changed", "바뀜")
}

func featureItem(ctx context.Context, s *snaps, section string, f changes.NoteFeature, l outlang.Lang) (item, error) {
	var repos []string
	for _, p := range f.Repos {
		repos = append(repos, p.Repo)
	}
	it := item{key: f.Key, section: section,
		head: fmt.Sprintf(l.Pick("Feature \"%s\" %s in %s.", "기능 \"%s\" %s — %s."), f.Name, featureVerb(section, l), strings.Join(repos, ", "))}
	// what the feature is for and why it changed come first: the evidence of
	// an item is bounded and these are what a release note is written from
	if p := s.purpose(ctx, f.ID); p != "" {
		it.add(metric(l.Pick("[what the feature is for] ", "[이 기능이 하는 일] ")+p, changes.StoryRef{}), l.Pick("what the feature is for", "기능 설명"))
	}
	for _, part := range f.Repos {
		var paths []string
		for _, file := range part.Files {
			if _, p := splitFile(file); p != "" {
				paths = append(paths, p)
			} else {
				paths = append(paths, file)
			}
		}
		addWhy(ctx, s, &it, part.Repo, paths, l)
	}
	for _, part := range f.Repos {
		if err := addPart(ctx, s, &it, section, part, l); err != nil {
			return it, err
		}
	}
	return it, nil
}

// addPart adds what changed in one repository of a feature: the facts, the
// changed lines (or the files of an added or removed one), the places using
// the change and the screen parts.
func addPart(ctx context.Context, s *snaps, it *item, section string, part changes.NoteFeaturePart, l outlang.Lang) error {
	row, err := s.row(ctx, part.ChangeID)
	if err != nil {
		return err
	}
	var b strings.Builder
	fmt.Fprintf(&b, l.Pick("[%s · commit %s] files: %s", "[%s · 커밋 %s] 파일: %s"), part.Repo, short(part.Commit), strings.Join(part.Files, ", "))
	if len(part.Symbols) > 0 {
		var names []string
		for _, sym := range part.Symbols {
			n := sym.Name
			if sym.Kind != "" {
				n += " (" + sym.Kind + ")"
			}
			if sym.New {
				n += l.Pick(" new", " 새로 생김")
			}
			names = append(names, n)
		}
		fmt.Fprintf(&b, l.Pick("\nchanged symbols: %s", "\n바뀐 심볼: %s"), strings.Join(names, ", "))
		if part.MoreSymbols > 0 {
			fmt.Fprintf(&b, l.Pick(" and %d more", " 외 %d개"), part.MoreSymbols)
		}
	}
	if len(part.Reaches)+part.MoreReaches > 0 {
		fmt.Fprintf(&b, l.Pick("\nplaces outside the change that use it: %d", "\n바뀐 코드를 쓰는 바깥 자리: %d곳"), len(part.Reaches)+part.MoreReaches)
	}
	if len(part.Parts) > 0 {
		var names []string
		for _, p := range part.Parts[:min(len(part.Parts), 6)] {
			names = append(names, fmt.Sprintf("%s %s (%s:%d)", p.Kind, p.Name, p.File, p.Line))
		}
		fmt.Fprintf(&b, l.Pick("\nparts: %s", "\n구성 요소: %s"), strings.Join(names, ", "))
		if more := len(part.Parts) - 6 + part.MoreParts; more > 0 {
			fmt.Fprintf(&b, l.Pick(" and %d more", " 외 %d개"), more)
		}
	}
	first := ""
	if len(part.Files) > 0 {
		first = part.Files[0]
	}
	if !strings.Contains(first, ":") && first != "" {
		first = part.Repo + ":" + first
	}
	it.add(metric(b.String(), changes.StoryRef{File: first}), l.Pick("the change log's facts of ", "변경 기록의 사실: ")+part.Repo)

	for i, sym := range part.Symbols {
		if i >= partSymbolsMax {
			break
		}
		if len(sym.Lines) > 0 {
			quote := fmt.Sprintf(l.Pick("[changed lines of %s · - before, + after] %s", "[%s 의 바뀐 줄 · - 전, + 후] %s"), sym.Name, sym.File) + "\n" + diffText(sym.Lines)
			it.add(metric(quote, changes.StoryRef{File: sym.File, Line: sym.Line, EndLine: endOf(sym.Line, sym.EndLine)}),
				fmt.Sprintf(l.Pick("changed lines of %s", "%s 의 바뀐 줄"), sym.Name))
		}
		// the symbol as it reads now, around its first new line
		at := sym.Line
		for _, ln := range sym.Lines {
			if ln.Op == "+" {
				at = ln.New
				break
			}
		}
		repo, path := splitFile(sym.File)
		p, ok, err := s.span(ctx, row.now, repo, path, at, at, 0, "")
		if err != nil {
			return err
		}
		if ok {
			it.add(p, fmt.Sprintf(l.Pick("%s as it reads now", "%s 의 지금 코드"), sym.Name))
		}
	}
	if section == SectionAdded || section == SectionRemoved {
		snap := row.now
		if section == SectionRemoved {
			snap = row.prev
		}
		for i, file := range part.Files {
			if i >= partFilesMax {
				break
			}
			repo, path := splitFile(file)
			if repo == "" {
				repo, path = part.Repo, file
			}
			p, ok, err := s.span(ctx, snap, repo, path, 1, headLines, 0, "")
			if err != nil {
				return err
			}
			if ok {
				p.ref = changes.StoryRef{File: repo + ":" + path, Line: 1}
				role := fmt.Sprintf(l.Pick("start of %s as added", "새로 생긴 %s 의 앞부분"), repo+":"+path)
				if section == SectionRemoved {
					role = fmt.Sprintf(l.Pick("start of %s before it was removed (gone now)", "지우기 전 %s 의 앞부분(지금은 없음)"), repo+":"+path)
				}
				it.add(p, role)
			}
		}
	}
	for i, r := range part.Reaches {
		if i >= partReachesMax {
			break
		}
		repo, path := splitFile(r.File)
		snap, err := s.newestOf(ctx, repo)
		if err != nil {
			return err
		}
		role := fmt.Sprintf(l.Pick("uses %s (%s): %s:%d", "%s 를 쓰는 곳(%s): %s:%d"), r.From, r.Via, r.File, r.Line)
		p, ok, err := s.span(ctx, snap, repo, path, max(r.Line, 1), max(r.Line, 1), 0, "")
		if err != nil {
			return err
		}
		if !ok {
			quote := "[" + role + "]"
			if r.Symbol != "" {
				quote += " " + r.Symbol
			}
			if r.Detail != "" {
				quote += " (" + r.Detail + ")"
			}
			p = metric(quote, changes.StoryRef{File: r.File, Line: r.Line})
		}
		it.add(p, role)
	}
	for i, u := range part.Users {
		if i >= partReachesMax {
			break
		}
		p, role, err := userPiece(ctx, s, row, part.Repo, u, l)
		if err != nil {
			return err
		}
		it.add(p, role)
	}
	return nil
}

// addWhy adds the subjects of the week's commits of repo that touched paths.
func addWhy(ctx context.Context, s *snaps, it *item, repo string, paths []string, l outlang.Lang) {
	list := s.subjects(ctx, repo, paths)
	if len(list) == 0 {
		return
	}
	quote := fmt.Sprintf(l.Pick("[commit messages of the week in %s that touched these files]", "[이 파일들을 건드린 이번 주 %s 커밋 메시지]"), repo) + "\n- " + strings.Join(list, "\n- ")
	it.add(metric(quote, changes.StoryRef{}), fmt.Sprintf(l.Pick("why it changed: commit messages of %s", "바꾼 이유: %s 커밋 메시지"), repo))
}
