package impact

import (
	"fmt"
	"regexp"
	"sort"
	"strings"
	"unicode"

	"github.com/forgen-team/atlas/internal/filerole"
)

// A field is often called by another name in the code that handles it: the
// payment method column 결제수단 is `method`, `MethodBucket` and
// `emptyByMethod` in the statistics code, and those files never name
// 결제수단. The code about the table says which name it uses, in its
// comments: "결제수단(수금상세.결제수단·…) → ByMethod 칸" above
// `paymentMethodBucket`. A field user about the table (affinity ≥
// expandAffinity) whose comment names the field gives the code names on
// that comment line and the declaration the comment documents; the files
// naming such a name, if few files do (a rare name is one thing), use the
// field under it. They are leaves at depth 1, after the field users.

// Alias limits [실측 — I1 정답 대조로 정함, 2026-12-11].
const (
	// aliasMaxFiles: a code name in more files than this is a common word
	// (paymentMethod, createdAt), not this field's name.
	aliasMaxFiles = 40
	// aliasMain: alias users in the main result (the rest are dropped:
	// held back, they would keep room the field users need).
	aliasMain = 30
	// aliasDocGap: a declaration this many lines or fewer below the
	// comment is the one it documents.
	aliasDocGap = 3
)

// codeName is an identifier with a lower-to-upper turn (camelCase,
// PascalCase: paymentMethodBucket, ByMethod) — a name, not a word.
var codeName = regexp.MustCompile(`[A-Za-z][A-Za-z0-9]*[a-z0-9][A-Z][A-Za-z0-9]*`)

// declared is the name a declaration line declares.
var declared = regexp.MustCompile(`^\s*(?:export\s+)?(?:default\s+)?(?:async\s+)?(?:function\*?|const|let|var|type|interface|class|enum)\s+([A-Za-z_$][\w$]*)`)

// codeNames are the code names the comments of content give the field: on
// a comment line naming it, the names in that comment and the name the
// comment documents (the next declaration, at most aliasDocGap lines on).
func codeNames(content, field string) []string {
	lines := strings.Split(content, "\n")
	seen := map[string]bool{}
	var out []string
	add := func(n string) {
		if !seen[n] && n != field && fieldName(n) {
			seen[n] = true
			out = append(out, n)
		}
	}
	for i, line := range lines {
		at := commentStart(line)
		if at < 0 || !strings.Contains(line[at:], field) {
			continue
		}
		com := line[at:]
		for _, m := range codeName.FindAllStringIndex(com, -1) {
			// a path, a file or a member ("deskPaymentsGrid.scss",
			// ":chartId", "x.someField") is not the comment naming the field
			if m[0] > 0 && strings.ContainsRune("/.:#", rune(com[m[0]-1])) || m[1] < len(com) && strings.ContainsRune("/.(", rune(com[m[1]])) {
				continue
			}
			add(com[m[0]:m[1]])
		}
		for j := i + 1; j < len(lines) && j <= i+aliasDocGap+1; j++ {
			if m := declared.FindStringSubmatch(lines[j]); m != nil {
				if codeName.MatchString(m[1]) && codeName.FindString(m[1]) == m[1] {
					add(m[1])
				}
				break
			}
			if commentStart(lines[j]) < 0 && strings.TrimSpace(lines[j]) != "" {
				break // code that is not a declaration: the comment documents nothing
			}
		}
	}
	return out
}

// actionWords start names of actions (getPatientsList, useXQuery,
// handleClick), not of a field.
var actionWords = map[string]bool{"get": true, "set": true, "use": true, "fetch": true, "load": true, "save": true, "create": true,
	"update": true, "delete": true, "remove": true, "handle": true, "on": true, "is": true, "has": true, "to": true, "build": true,
	"make": true, "find": true, "list": true, "post": true, "put": true, "patch": true, "send": true, "render": true, "with": true}

// fieldName: n can name a field — not a key (chartId) and not an action.
func fieldName(n string) bool {
	if KeyColumn(n) {
		return false
	}
	end := strings.IndexFunc(n, unicode.IsUpper)
	if end <= 0 {
		return true // PascalCase: a type or a value name
	}
	return !actionWords[n[:end]]
}

// commentStart is where a comment starts on line (// … , /* … , a " * …"
// doc line, <!-- …), else -1.
func commentStart(line string) int {
	t := strings.TrimLeftFunc(line, unicode.IsSpace)
	if strings.HasPrefix(t, "*") {
		return len(line) - len(t)
	}
	best := -1
	for _, m := range []string{"//", "/*", "<!--"} {
		if i := strings.Index(line, m); i >= 0 && (best < 0 || i < best) {
			if m == "//" && i > 0 && line[i-1] == ':' {
				continue // a URL
			}
			best = i
		}
	}
	return best
}

// aliasUsers reaches the files naming the field's code names (from the
// field users about the table) that do not name the field.
func (w *walker) aliasUsers(c columnSeed, users []fieldUser) error {
	if c.column == "" || c.reference() {
		return nil
	}
	known := map[int64]bool{}
	var cands []string
	have := map[string]bool{}
	for _, u := range users {
		known[u.file] = true
		if u.affinity < expandAffinity {
			continue
		}
		for _, n := range u.names {
			if !have[n] {
				have[n] = true
				cands = append(cands, n)
			}
		}
	}
	var names []string
	for _, n := range cands {
		var files int
		err := w.db.QueryRowContext(w.ctx, `SELECT COUNT(*) FROM code_fts x JOIN files f ON f.id = x.rowid
			WHERE code_fts MATCH ? AND f.snapshot_id IN (`+w.in+`)`, append([]any{ftsPhrase(n)}, w.snaps...)...).Scan(&files)
		if err != nil {
			return fmt.Errorf("alias %s: %w", n, err)
		}
		if files > 0 && files <= aliasMaxFiles {
			names = append(names, n)
		}
	}
	if len(names) == 0 {
		return nil
	}
	terms := make([]string, len(names))
	for i, n := range names {
		terms[i] = ftsPhrase(n)
	}
	rows, err := w.db.QueryContext(w.ctx, `SELECT f.id, src.name, f.path, COALESCE(f.lang, ''), x.content FROM code_fts x
		JOIN files f ON f.id = x.rowid JOIN snapshots sn ON sn.id = f.snapshot_id JOIN sources src ON src.id = sn.source_id
		WHERE code_fts MATCH ? AND f.snapshot_id IN (`+w.in+`) AND f.excluded_reason IS NULL`,
		append([]any{strings.Join(terms, " OR ")}, w.snaps...)...)
	if err != nil {
		return fmt.Errorf("alias users of %s.%s: %w", c.table, c.column, err)
	}
	type hit struct {
		u    fieldUser
		name string
	}
	var hits []hit
	seen := map[string]bool{}
	for rows.Next() {
		var u fieldUser
		var lang, content string
		if err := rows.Scan(&u.file, &u.source, &u.path, &lang, &content); err != nil {
			rows.Close()
			return err
		}
		if known[u.file] || !CodeLangs[lang] || filerole.IsTest(u.path) || seen[sharedKey(u.source, u.path)] {
			continue
		}
		low := strings.ToLower(content)
		name := ""
		for _, n := range names {
			if ls := mentionLines(low, strings.ToLower(n)); len(ls) > 0 {
				u.lines = append(u.lines, ls...)
				if name == "" {
					name = n
				}
			}
		}
		if len(u.lines) == 0 {
			continue
		}
		seen[sharedKey(u.source, u.path)] = true
		sort.Ints(u.lines)
		hits = append(hits, hit{u, name})
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}
	sort.SliceStable(hits, func(i, j int) bool { return len(hits[i].u.lines) > len(hits[j].u.lines) })
	seed := w.nodes[c.seed]
	for i, h := range hits {
		if i >= aliasMain {
			break
		}
		n, err := w.makeNode(h.u.file, 0)
		if err != nil {
			return err
		}
		w.leaf[n.ID] = true
		via := Via{Kind: "field", Certainty: "name_only", Line: h.u.lines[0], Detail: c.table + "." + c.column + " (" + h.name + ")"}
		if r := w.reach(n, seed, via); r != nil {
			r.Score = fieldScore(len(h.u.lines), 0) * 0.9
		}
	}
	return nil
}
