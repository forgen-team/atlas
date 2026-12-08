package extract

import (
	"strings"

	"github.com/forgen-team/atlas/internal/evidence"
)

// prismaScalars are the Prisma scalar field types (others are models,
// enums or composite types).
var prismaScalars = map[string]bool{"String": true, "Boolean": true, "Int": true, "BigInt": true, "Float": true,
	"Decimal": true, "DateTime": true, "Json": true, "Bytes": true, "Unsupported": true}

// analyzePrisma reads the models of a Prisma schema file (schemaTables
// format prisma) as tables: scalar and enum fields are columns (type, @map
// db name, @id / @@id primary key, NOT NULL unless optional `?` or a list),
// @relation(fields: [a], references: [b]) makes column a a foreign key to the
// related model's table, @@map names the table. Each model is a symbol.
func analyzePrisma(f *facts, src string) {
	lines := strings.Split(src, "\n")
	enums := map[string]bool{}
	for _, l := range lines {
		if fs := strings.Fields(stripPrismaComment(l)); len(fs) >= 2 && (fs[0] == "enum" || fs[0] == "type") {
			enums[fs[1]] = true
		}
	}
	models := map[string]string{} // model → table name, for references
	var defs []*tableDef
	type pendingRef struct {
		t          *tableDef
		cols, refs []string
		model      string
	}
	var refs []pendingRef
	for i := 0; i < len(lines); i++ {
		fs := strings.Fields(stripPrismaComment(lines[i]))
		if len(fs) < 2 || fs[0] != "model" && fs[0] != "view" {
			continue
		}
		start, name := i+1, fs[1]
		td := &tableDef{local: name, name: name, line: start, orm: "model"}
		var ids []string
		end := start
		for i++; i < len(lines); i++ {
			l := strings.TrimSpace(stripPrismaComment(lines[i]))
			if strings.HasPrefix(l, "}") {
				end = i + 1
				break
			}
			if l == "" {
				continue
			}
			if rest, ok := strings.CutPrefix(l, "@@"); ok {
				switch {
				case strings.HasPrefix(rest, "map("):
					if s, ok := firstQuoted(rest); ok {
						td.name = s
					}
				case strings.HasPrefix(rest, "id("):
					ids = bracketList(rest)
				}
				continue
			}
			ff := strings.Fields(l)
			if len(ff) < 2 {
				continue
			}
			col := column{Name: ff[0]}
			typ := ff[1]
			optional, list := strings.HasSuffix(typ, "?"), strings.HasSuffix(typ, "[]")
			typ = strings.TrimSuffix(strings.TrimSuffix(typ, "?"), "[]")
			if i := strings.IndexByte(typ, '('); i > 0 { // Unsupported("…")
				typ = typ[:i]
			}
			attrs := strings.Join(ff[2:], " ")
			if !prismaScalars[typ] && !enums[typ] {
				if r := attrValue(attrs, "@relation"); r != "" {
					if cols := namedList(r, "fields"); len(cols) > 0 {
						refs = append(refs, pendingRef{t: td, cols: cols, refs: namedList(r, "references"), model: typ})
					}
				}
				continue // a relation field, not a column
			}
			col.Type = typ
			col.NotNull = !optional && !list
			col.PK = strings.Contains(attrs, "@id")
			if m := attrValue(attrs, "@map"); m != "" {
				col.DBName, _ = firstQuoted(m)
			}
			td.columns = append(td.columns, col)
		}
		for c := range td.columns {
			for _, id := range ids {
				if td.columns[c].Name == id {
					td.columns[c].PK = true
				}
			}
		}
		models[name] = td.name
		defs = append(defs, td)
		f.symbols = append(f.symbols, symbol{kind: "model", name: name, qual: name, start: start, end: end,
			exported: true, complexity: -1, hash: evidence.SpanHash(src, start, end)})
	}
	for _, r := range refs {
		for k, c := range r.cols {
			for j := range r.t.columns {
				col := &r.t.columns[j]
				if col.Name != c {
					continue
				}
				ref := "id"
				if k < len(r.refs) {
					ref = r.refs[k]
				}
				if tbl, ok := models[r.model]; ok {
					col.Ref = &colRef{Table: tbl, Column: ref}
				} else {
					col.refLocal, col.refCol = r.model, ref // a model of another schema file
				}
			}
		}
	}
	for _, td := range defs {
		f.tables = append(f.tables, *td)
	}
}

func stripPrismaComment(l string) string {
	if i := strings.Index(l, "//"); i >= 0 {
		return l[:i]
	}
	return l
}

// attrValue is the argument text of attribute name in attrs: @map("x") → "x" (with quotes).
func attrValue(attrs, name string) string {
	i := strings.Index(attrs, name+"(")
	if i < 0 {
		return ""
	}
	rest := attrs[i+len(name)+1:]
	depth := 1
	for j, r := range rest {
		switch r {
		case '(':
			depth++
		case ')':
			depth--
			if depth == 0 {
				return rest[:j]
			}
		}
	}
	return rest
}

func firstQuoted(s string) (string, bool) {
	i := strings.IndexByte(s, '"')
	if i < 0 {
		return "", false
	}
	j := strings.IndexByte(s[i+1:], '"')
	if j < 0 {
		return "", false
	}
	return s[i+1 : i+1+j], true
}

// namedList reads `key: [a, b]` from an attribute's arguments.
func namedList(args, key string) []string {
	i := strings.Index(args, key+":")
	if i < 0 {
		return nil
	}
	return bracketList(args[i+len(key)+1:])
}

// bracketList reads the first [a, b(sort: Desc)] list as ["a", "b"].
func bracketList(s string) []string {
	i := strings.IndexByte(s, '[')
	j := strings.IndexByte(s, ']')
	if i < 0 || j < i {
		return nil
	}
	var out []string
	for _, p := range strings.Split(s[i+1:j], ",") {
		p = strings.TrimSpace(p)
		if k := strings.IndexByte(p, '('); k >= 0 {
			p = p[:k]
		}
		if p != "" {
			out = append(out, p)
		}
	}
	return out
}
