package flow

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"
)

// 칸 단위 읽기·쓰기: 그래프의 db 간선은 표와 동작(select·insert…)만 안다. 칸은
// 화면을 그릴 때 함수 원문에서 그 표의 쿼리 체인(kysely 식 문자열 쿼리)을 읽어
// 표 정의의 칸 이름과 맞는 것만 남긴다. 못 읽으면(set(변수) 등) 표 단위로 둔다.

// chainStart matches a query builder call naming a table by a string:
// db.selectFrom('order'), .leftJoin('order_item as i', …).
var chainStart = regexp.MustCompile(`\.(selectFrom|insertInto|updateTable|deleteFrom|mergeInto|replaceInto|innerJoin|leftJoin|rightJoin|fullJoin)\(\s*['"` + "`" + `]([^'"` + "`" + `\n]+)['"` + "`" + `]`)

// quoted matches a string literal on one line.
var quoted = regexp.MustCompile(`'([^'\n]*)'|"([^"\n]*)"`)

// writeCall matches the calls whose object argument names written columns.
var writeCall = regexp.MustCompile(`\.(set|values)\(`)

// colUse is what one query (or a whole feature) does on one table: the
// columns it reads and writes; *All when it could not tell which.
type colUse struct {
	read, write       bool
	reads, writes     []string
	readAll, writeAll bool
}

func (u *colUse) merge(o colUse) {
	u.read, u.write = u.read || o.read, u.write || o.write
	u.readAll, u.writeAll = u.readAll || o.readAll, u.writeAll || o.writeAll
	u.reads, u.writes = addAll(u.reads, o.reads), addAll(u.writes, o.writes)
}

func addAll(list, more []string) []string {
	for _, s := range more {
		if !slices.Contains(list, s) {
			list = append(list, s)
		}
	}
	return list
}

// queryColumns reads what the queries on table in body do with its columns.
// op is the db edge's op: select, insert, update, delete, merge or "".
func queryColumns(body, table, op string, columns []string) colUse {
	u := colUse{read: true, write: op != "" && op != "select"}
	known := func(name string) bool { return slices.Contains(columns, name) }
	found := false
	for _, m := range chainStart.FindAllStringSubmatchIndex(body, -1) {
		lit := body[m[4]:m[5]]
		if queryTable(lit) != table {
			continue
		}
		found = true
		alias := table
		if i := strings.Index(strings.ToLower(lit), " as "); i >= 0 {
			alias = strings.TrimSpace(lit[i+4:])
		}
		method := body[m[2]:m[3]]
		join := strings.HasSuffix(method, "Join")
		seg := body[m[0]:statementEnd(body, m[0])]
		// 쓰는 칸: set({…}) · values({…}) 의 키
		var skip [][2]int
		if !join && method != "selectFrom" {
			for _, w := range writeCall.FindAllStringIndex(seg, -1) {
				end := closeOf(seg, w[1]-1)
				skip = append(skip, [2]int{w[1], end})
				keys, ok := objectKeys(seg[w[1]:end])
				if !ok {
					u.writeAll = true
					continue
				}
				for _, k := range keys {
					if known(k) && !slices.Contains(u.writes, k) {
						u.writes = append(u.writes, k)
					}
				}
			}
		}
		if strings.Contains(seg, ".selectAll(") && !join {
			u.readAll = true
		}
		for _, q := range quoted.FindAllStringSubmatchIndex(seg, -1) {
			if inside(skip, q[0]) {
				continue
			}
			var s string
			if q[2] >= 0 {
				s = seg[q[2]:q[3]]
			} else {
				s = seg[q[4]:q[5]]
			}
			name, ok := columnOf(s, alias, table, join)
			if ok && known(name) && !slices.Contains(u.reads, name) {
				u.reads = append(u.reads, name)
			}
		}
	}
	if !found {
		u.readAll, u.writeAll = true, u.write
	}
	if op == "delete" {
		u.writeAll = true
	}
	if u.write && len(u.writes) == 0 {
		u.writeAll = true
	}
	return u
}

// queryTable is the table a query string names: "schema.order as o" → "order".
func queryTable(s string) string {
	s = strings.TrimSpace(s)
	if i := strings.Index(strings.ToLower(s), " as "); i >= 0 {
		s = s[:i]
	}
	if i := strings.LastIndexByte(s, '.'); i >= 0 {
		s = s[i+1:]
	}
	return strings.TrimSpace(s)
}

// columnOf is the column a query string names for the table: "name",
// "t.name", "t.name as x". join: only names qualified by the table count.
func columnOf(s, alias, table string, join bool) (string, bool) {
	s = strings.TrimSpace(s)
	if i := strings.Index(strings.ToLower(s), " as "); i >= 0 {
		s = strings.TrimSpace(s[:i])
	}
	q, name, ok := strings.Cut(s, ".")
	if !ok {
		return s, !join && s != ""
	}
	if strings.Contains(name, ".") || (q != alias && q != table) {
		return "", false
	}
	return name, name != ""
}

func inside(spans [][2]int, at int) bool {
	for _, s := range spans {
		if at >= s[0] && at < s[1] {
			return true
		}
	}
	return false
}

// statementEnd is where the query chain starting at from ends: the first
// ";" outside brackets, or the bracket that closes around it.
func statementEnd(s string, from int) int {
	depth := 0
	for i := from; i < len(s) && i < from+4000; i++ {
		switch c := s[i]; c {
		case '\'', '"', '`':
			i = stringEnd(s, i)
		case '(', '[', '{':
			depth++
		case ')', ']', '}':
			depth--
			if depth < 0 {
				return i
			}
		case ';':
			if depth == 0 {
				return i
			}
		}
	}
	return min(len(s), from+4000)
}

// closeOf is the index of the bracket closing the one at open (len(s) when it does not close).
func closeOf(s string, open int) int {
	depth := 0
	for i := open; i < len(s); i++ {
		switch s[i] {
		case '\'', '"', '`':
			i = stringEnd(s, i)
		case '(', '[', '{':
			depth++
		case ')', ']', '}':
			depth--
			if depth == 0 {
				return i
			}
		}
	}
	return len(s)
}

// stringEnd is the index of the quote closing the string literal at i.
func stringEnd(s string, i int) int {
	q := s[i]
	for j := i + 1; j < len(s); j++ {
		switch s[j] {
		case '\\':
			j++
		case q:
			return j
		case '\n':
			if q != '`' {
				return j
			}
		}
	}
	return len(s) - 1
}

// objectKeys are the top-level keys of the object literal arg starts with
// (the first object of an array). false when arg is not one (a variable) or
// spreads another object.
func objectKeys(arg string) ([]string, bool) {
	arg = strings.TrimSpace(arg)
	if strings.HasPrefix(arg, "[") {
		arg = strings.TrimSpace(arg[1:])
	}
	if !strings.HasPrefix(arg, "{") {
		return nil, false
	}
	body := arg[1:closeOf(arg, 0)]
	var keys []string
	depth, start := 0, 0
	part := func(p string) bool {
		p = strings.TrimSpace(p)
		switch {
		case p == "":
			return true
		case strings.HasPrefix(p, "..."):
			return false
		}
		k := p
		if i := strings.IndexByte(p, ':'); i >= 0 {
			k = p[:i]
		}
		keys = append(keys, strings.Trim(strings.TrimSpace(k), `'"[]`))
		return true
	}
	for i := 0; i < len(body); i++ {
		switch c := body[i]; c {
		case '\'', '"', '`':
			i = stringEnd(body, i)
		case '(', '[', '{':
			depth++
		case ')', ']', '}':
			depth--
		case ',':
			if depth == 0 {
				if !part(body[start:i]) {
					return nil, false
				}
				start = i + 1
			}
		}
	}
	if !part(body[start:]) {
		return nil, false
	}
	return keys, true
}

// bookkeeping columns (keys, timestamps, who changed it) say nothing about
// what a feature does with the data: they are left out of what is shown.
func bookkeeping(col string) bool {
	c := strings.ToLower(col)
	switch c {
	case "pk", "id", "uuid":
		return true
	}
	for _, suf := range []string{"_pk", "_id", "_at", "_by"} {
		if strings.HasSuffix(c, suf) {
			return true
		}
	}
	return false
}

func business(cols []string) []string {
	out := []string{}
	for _, c := range cols {
		if !bookkeeping(c) {
			out = append(out, c)
		}
	}
	return out
}

// bodies reads function bodies from the stored file text (cached per call).
type bodies struct {
	ctx   context.Context
	db    *sql.DB
	ix    *index
	lines map[int64][]string
}

func (ix *index) bodies(ctx context.Context, db *sql.DB) *bodies {
	return &bodies{ctx: ctx, db: db, ix: ix, lines: map[int64][]string{}}
}

func (b *bodies) of(sym int64) (string, error) {
	s := b.ix.symbols[sym]
	if s == nil {
		return "", nil
	}
	lines, ok := b.lines[s.fileID]
	if !ok {
		text, err := b.ix.content(b.ctx, b.db, s.fileID)
		if err != nil {
			return "", err
		}
		lines = strings.Split(text, "\n")
		b.lines[s.fileID] = lines
	}
	var end int
	err := b.db.QueryRowContext(b.ctx, `SELECT COALESCE(end_line, 0) FROM symbols WHERE id = ?`, sym).Scan(&end)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return "", fmt.Errorf("flow symbol end %d: %w", sym, err)
	}
	start := max(s.line, 1)
	if end < start {
		end = start + 80
	}
	return strings.Join(lines[min(start-1, len(lines)):min(end, len(lines))], "\n"), nil
}
