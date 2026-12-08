package extract

import (
	"cmp"
	"slices"

	"unicode"
	"unicode/utf8"
)

// linkORM resolves the foreign keys of entity and model tables and adds the
// db edges of their uses: entity uses (getRepository(User).find()) through
// the class binding (static, via entity), model uses (prisma.user.findMany())
// by the model accessor (string_match, via model). Both carry the op.
func (l *linker) linkORM(out *linkOutput, tables map[bindingKey]int) {
	models := map[string][]int{} // model accessor (user) → tables
	for ti, t := range out.tables {
		if t.orm == "model" {
			k := lowerFirst(t.local)
			models[k] = append(models[k], ti)
		}
	}
	for ti := range out.tables {
		l.resolveORMRefs(out, ti, tables, models)
	}
	for fi, f := range l.facts {
		for _, u := range f.entityUses {
			ti, ok := tables[l.canonical(fi, u.name, 0)]
			if !ok || out.tables[ti].orm != "entity" {
				continue
			}
			t := out.tables[ti]
			l.dbEdge(fi, u.sym, t, "static", map[string]any{"table": t.name, "via": "entity", "op": u.op})
		}
		for _, u := range f.modelUses {
			for _, ti := range models[u.name] {
				t := out.tables[ti]
				l.dbEdge(fi, u.sym, t, "string_match", map[string]any{"table": t.name, "via": "model", "op": u.op})
			}
		}
	}
}

// resolveORMRefs turns a column's reference (entity class or model name)
// into the referenced table's name and column db name.
func (l *linker) resolveORMRefs(out *linkOutput, ti int, tables map[bindingKey]int, models map[string][]int) {
	t := &out.tables[ti]
	if t.orm == "" {
		return
	}
	for c := range t.columns {
		col := &t.columns[c]
		if col.refLocal == "" || col.Ref != nil {
			continue
		}
		to := -1
		switch t.orm {
		case "entity":
			if j, ok := tables[l.canonical(t.file, col.refLocal, 0)]; ok && out.tables[j].orm == "entity" {
				to = j
			}
		case "model":
			if js := models[lowerFirst(col.refLocal)]; len(js) > 0 {
				to = js[0]
			}
		}
		if to < 0 {
			continue
		}
		target := out.tables[to]
		name := col.refCol
		if k := slices.IndexFunc(target.columns, func(tc column) bool { return tc.Name == col.refCol }); k >= 0 {
			name = cmp.Or(target.columns[k].DBName, target.columns[k].Name)
		}
		col.Ref = &colRef{Table: target.name, Column: name}
	}
}

// ormCovers: a plain identifier use of an entity table that an entity use of
// the same symbol already records with its op, or a reference from another
// entity's declaration (a relation: a foreign key, not a use).
func (l *linker) ormCovers(fi int, name string, owner int32, t tableRow) bool {
	if t.orm != "entity" {
		return false
	}
	for _, u := range l.facts[fi].entityUses {
		if u.name == name && u.sym == owner {
			return true
		}
	}
	for _, d := range l.facts[fi].tables {
		if d.orm == "entity" && owner >= 0 && l.facts[fi].symbols[owner].qual == d.local {
			return true
		}
	}
	return false
}

func lowerFirst(s string) string {
	r, n := utf8.DecodeRuneInString(s)
	if n == 0 {
		return s
	}
	return string(unicode.ToLower(r)) + s[n:]
}
