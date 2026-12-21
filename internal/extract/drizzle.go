package extract

import (
	"regexp"
	"strings"

	"github.com/forgen-team/atlas/internal/extract/rulepack"
)

// tableOp is the query op of identifier i when it is the table argument of
// a query builder call of the tableRefs rules (drizzle db.insert(t) → insert), else "".
func (a *analyzer) tableOp(i int) string {
	p := a.parent(i)
	if p < 0 || a.kind(p) != "arguments" {
		return ""
	}
	call := a.parent(p)
	if call < 0 || a.kind(call) != "call_expression" {
		return ""
	}
	_, prop, ok := a.memberParts(a.callee(call))
	if !ok {
		return ""
	}
	op, ok := a.rules.TableRefOps[prop]
	if !ok || argAt(a.args(call), op.TableArg) != i {
		return ""
	}
	return op.Op
}

// relationalQuery records db.query.<table>.findMany() / findFirst()
// (relationalQueries rules): the table is named by its schema key (the
// table binding's exported name).
func (a *analyzer) relationalQuery(i, fn int) {
	o, prop, ok := a.memberParts(fn)
	if !ok || a.rules.RelationalOps[prop] == "" {
		return
	}
	q, name, ok := a.memberParts(o)
	if !ok {
		return
	}
	if _, qp, ok := a.memberParts(q); !ok || !a.rules.RelationalProp[qp] {
		return
	}
	a.f.relQueries = append(a.f.relQueries, tableStr{name: name, op: a.rules.RelationalOps[prop], line: a.line(i), sym: a.owner[i]})
}

// tableArgs: pgTable('t', …) / mysqlTable / sqliteTable / schema.table('t', …)
// (tables rules of the rule packs) and their argument positions.
func (a *analyzer) tableArgs(v int) (rulepack.TableArgs, bool) {
	if a.kind(v) != "call_expression" {
		return rulepack.TableArgs{}, false
	}
	fn := a.callee(v)
	switch {
	case fn < 0:
		return rulepack.TableArgs{}, false
	case a.kind(fn) == "identifier":
		ta, ok := a.tableFns[a.text(fn)]
		return ta, ok
	}
	o, prop, ok := a.memberParts(fn)
	if !ok || !a.schemaNames[a.baseName(o)] {
		return rulepack.TableArgs{}, false
	}
	ta, ok := a.rules.SchemaMethods[prop]
	return ta, ok
}

// tableCall records table definitions and string table references (kysely).
func (a *analyzer) tableCall(i, fn int) {
	if len(a.rules.TableStringOps) > 0 && a.kind(fn) == "identifier" && a.text(fn) == "sql" {
		if t := a.field(i, "arguments"); t >= 0 && a.kind(t) == "template_string" {
			a.sqlTemplate(i, t)
		}
		return
	}
	if _, prop, ok := a.memberParts(fn); ok {
		if op, ok := a.rules.TableStringOps[prop]; ok {
			if t := argAt(a.args(i), op.TableArg); t >= 0 {
				if s, ok := a.stringValue(t); ok {
					a.f.tableStrs = append(a.f.tableStrs, tableStr{name: tableName(s), op: op.Op, line: a.line(i), sym: a.owner[i]})
				}
			}
			return
		}
	}
	ta, ok := a.tableArgs(i)
	if !ok {
		return
	}
	as := a.args(i)
	nameArg := argAt(as, ta.NameArg)
	if nameArg < 0 {
		return
	}
	name, ok := a.stringValue(nameArg)
	if !ok {
		return
	}
	td := tableDef{name: name, line: a.line(i)}
	if p := a.parent(i); p >= 0 && a.kind(p) == "variable_declarator" {
		if n := a.field(p, "name"); n >= 0 {
			td.local = a.text(n)
		}
	}
	if c := argAt(as, ta.ColumnsArg); c >= 0 && c != nameArg && ta.Columns == rulepack.ColumnsDrizzle {
		td.columns = a.columns(c)
	}
	if ta.Columns == rulepack.ColumnsDrizzle && len(as) > 2 {
		a.tableKeys(td.columns, as[2])
	}
	a.f.tables = append(a.f.tables, td)
}

// columns reads { col: type('db_name').notNull(), … } or (t) => ({ … }).
// A spread of a const of the file ({ ...common, extra: … }, the columns
// several tables share) adds that object's columns in its place.
func (a *analyzer) columns(v int) []column { return a.columnsIn(v, 0) }

// maxColumnSpreads bounds nested spreads (a const spreading another).
const maxColumnSpreads = 3

func (a *analyzer) columnsIn(v, depth int) []column {
	if a.isFunc(v) {
		body := a.field(v, "body")
		for body >= 0 && a.kind(body) == "parenthesized_expression" {
			inner := a.named(body)
			if len(inner) != 1 {
				return nil
			}
			body = inner[0]
		}
		if body < 0 {
			return nil
		}
		v = body
	}
	if a.kind(v) != "object" {
		return nil
	}
	var out []column
	for _, c := range a.named(v) {
		if a.kind(c) == "spread_element" && depth < maxColumnSpreads {
			if obj := a.spreadObject(c); obj >= 0 {
				out = append(out, a.columnsIn(obj, depth+1)...)
			}
			continue
		}
		if a.kind(c) != "pair" {
			continue
		}
		k, val := a.field(c, "key"), a.field(c, "value")
		if k < 0 || val < 0 {
			continue
		}
		col := column{Name: a.text(k)}
		if s, ok := a.stringValue(k); ok {
			col.Name = s
		}
		a.columnChain(&col, val)
		out = append(out, col)
	}
	return out
}

// spreadObject is the object literal a spread names: `...common` where the
// file declares `const common = { … }` (through `as const`, `satisfies T`
// and parentheses), else -1.
func (a *analyzer) spreadObject(spread int) int {
	inner := a.named(spread)
	if len(inner) != 1 || a.kind(inner[0]) != "identifier" {
		return -1
	}
	v, ok := a.consts[a.text(inner[0])]
	for ok && v >= 0 {
		switch a.kind(v) {
		case "object":
			return v
		case "as_expression", "satisfies_expression", "parenthesized_expression":
			kids := a.named(v)
			if len(kids) == 0 {
				return -1
			}
			v = kids[0]
		default:
			return -1
		}
	}
	return -1
}

// columnChain walks a builder chain down to its root call:
// serial('id').primaryKey() → type serial, db name "id", primary key; on the
// way it notes .notNull() and .references(() => other.id).
func (a *analyzer) columnChain(col *column, v int) {
	for a.kind(v) == "call_expression" {
		fn := a.callee(v)
		if fn < 0 {
			return
		}
		if a.kind(fn) == "identifier" {
			col.Type, col.DBName = a.text(fn), a.firstString(v)
			return
		}
		o, prop, ok := a.memberParts(fn)
		if !ok {
			return
		}
		if a.kind(o) != "call_expression" {
			// t.serial('id') (callback style) — the property is the type.
			col.Type, col.DBName = prop, a.firstString(v)
			return
		}
		a.columnModifier(col, prop, v)
		v = o
	}
}

func (a *analyzer) columnModifier(col *column, prop string, call int) {
	switch prop {
	case "primaryKey":
		col.PK = true
	case "notNull":
		col.NotNull = true
	case "references":
		if as := a.args(call); len(as) > 0 && a.isFunc(as[0]) {
			col.refLocal, col.refCol = a.memberRef(a.field(as[0], "body"))
		}
	}
}

func (a *analyzer) firstString(call int) string {
	if as := a.args(call); len(as) > 0 {
		s, _ := a.stringValue(as[0])
		return s
	}
	return ""
}

// memberRef reads `other.id` (through parentheses) as ("other", "id").
func (a *analyzer) memberRef(v int) (local, prop string) {
	for v >= 0 && a.kind(v) == "parenthesized_expression" {
		inner := a.named(v)
		if len(inner) != 1 {
			return "", ""
		}
		v = inner[0]
	}
	o, p, ok := a.memberParts(v)
	if !ok || a.kind(o) != "identifier" {
		return "", ""
	}
	return a.text(o), p
}

// tableKeys reads the third pgTable argument (t) => [ … ] for composite
// keys: primaryKey({ columns: [t.a, t.b] }) / primaryKey(t.a, t.b) and
// foreignKey({ columns: [t.a], foreignColumns: [other.id] }).
func (a *analyzer) tableKeys(cols []column, v int) {
	byName := map[string]*column{}
	for i := range cols {
		byName[cols[i].Name] = &cols[i]
	}
	a.each(v, func(c int) {
		if a.kind(c) != "call_expression" {
			return
		}
		fn := a.callee(c)
		if fn < 0 || a.kind(fn) != "identifier" {
			return
		}
		switch a.text(fn) {
		case "primaryKey":
			for _, m := range a.keyColumns(c, "columns") {
				if _, p := a.memberRef(m); byName[p] != nil {
					byName[p].PK = true
				}
			}
		case "foreignKey":
			from, to := a.keyColumns(c, "columns"), a.keyColumns(c, "foreignColumns")
			for i := range min(len(from), len(to)) {
				_, p := a.memberRef(from[i])
				if col := byName[p]; col != nil {
					col.refLocal, col.refCol = a.memberRef(to[i])
				}
			}
		}
	})
}

// keyColumns is the member list of primaryKey({ columns: [...] }), or its
// plain arguments (old style primaryKey(t.a, t.b)).
func (a *analyzer) keyColumns(call int, prop string) []int {
	as := a.args(call)
	if len(as) == 1 && a.kind(as[0]) == "object" {
		arr, ok := a.objectProps(as[0])[prop]
		if !ok || a.kind(arr) != "array" {
			return nil
		}
		return a.named(arr)
	}
	if prop != "columns" {
		return nil
	}
	return as
}

// each calls fn on v and every node under it.
func (a *analyzer) each(v int, fn func(int)) {
	fn(v)
	for _, c := range a.t.Children(v) {
		a.each(c, fn)
	}
}

// tableName normalizes a kysely table reference: "schema.t as x" → "t".
func tableName(s string) string {
	s = strings.TrimSpace(s)
	if i := strings.Index(strings.ToLower(s), " as "); i >= 0 {
		s = s[:i]
	}
	if i := strings.LastIndexByte(s, '.'); i >= 0 {
		s = s[i+1:]
	}
	return strings.TrimSpace(s)
}

// isTableCall reports whether v defines a table (tables rules).
func (a *analyzer) isTableCall(v int) bool {
	_, ok := a.tableArgs(v)
	return ok
}

// sqlTableRef is a table a raw SQL template reads or writes after its
// keyword: ${sql.id(schema, '수금상세')}, ${sql.id(schema)}."수리",
// "schema"."table" or "table".
var sqlTableRef = regexp.MustCompile(`(?i)\b(delete\s+from|from|join|into|update)\s+(?:\$\{\s*sql\.id\(\s*[^,()]*,\s*['"]([^'"]+)['"]\s*\)\s*\}|(?:\$\{[^}]*\}\s*\.\s*)?"([^"]+)"(?:\s*\.\s*"([^"]+)")?)`)

// sqlTemplate records the tables of a kysely raw SQL template (sql`…`):
// queries too wide for the builder (a filter's aggregate, a report) name
// their tables there.
func (a *analyzer) sqlTemplate(i, t int) {
	text := a.text(t)
	for _, m := range sqlTableRef.FindAllStringSubmatchIndex(text, -1) {
		name := ""
		switch {
		case m[4] >= 0:
			name = text[m[4]:m[5]]
		case m[8] >= 0:
			name = text[m[8]:m[9]]
		case m[6] >= 0:
			name = text[m[6]:m[7]]
		}
		if name == "" {
			continue
		}
		op := "select"
		switch kw := strings.ToLower(strings.Join(strings.Fields(text[m[2]:m[3]]), " ")); kw {
		case "delete from":
			op = "delete"
		case "into":
			op = "insert"
		case "update":
			op = "update"
		}
		line := a.line(t) + strings.Count(text[:m[0]], "\n")
		a.f.tableStrs = append(a.f.tableStrs, tableStr{name: name, op: op, line: line, sym: a.owner[i]})
	}
}
