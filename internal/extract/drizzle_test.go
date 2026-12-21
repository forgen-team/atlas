package extract

import (
	"fmt"
	"slices"
	"testing"
)

const drizzleSchemaTS = `import { pgTable, bigint, varchar, primaryKey, foreignKey, type AnyPgColumn } from 'drizzle-orm/pg-core'
export const users = pgTable('users', {
  pk: bigint('pk', { mode: 'number' }).primaryKey().generatedAlwaysAsIdentity(),
  name: varchar('name').default('').notNull(),
})
export const lookups = pgTable('lookups', {
  pk: bigint('pk', { mode: 'number' }),
  mallPk: bigint('mall_pk', { mode: 'number' }).notNull(),
  source: bigint('source_pk', { mode: 'number' }).references((): AnyPgColumn => lookups.pk),
  userPk: bigint('user_pk', { mode: 'number' }),
}, (table) => {
  return [primaryKey({ columns: [table.pk, table.mallPk] }), foreignKey({ columns: [table.userPk], foreignColumns: [users.pk] })]
})
export const legacy = pgTable('legacy', { a: bigint('a'), b: bigint('b') }, (t) => ({ pk: primaryKey(t.a, t.b) }))
`

func columnsOf(f *facts, table string) []string {
	var out []string
	for _, t := range f.tables {
		if t.name != table {
			continue
		}
		for _, c := range t.columns {
			out = append(out, fmt.Sprintf("%s pk=%v nn=%v ref=%s.%s", c.DBName, c.PK, c.NotNull, c.refLocal, c.refCol))
		}
	}
	return out
}

func TestDrizzleKeys(t *testing.T) {
	f := analyzeSnippet(t, "schema.ts", drizzleSchemaTS)
	for table, want := range map[string][]string{
		"users": {"pk pk=true nn=false ref=.", "name pk=false nn=true ref=."},
		"lookups": {"pk pk=true nn=false ref=.", "mall_pk pk=true nn=true ref=.", "source_pk pk=false nn=false ref=lookups.pk",
			"user_pk pk=false nn=false ref=users.pk"},
		"legacy": {"a pk=true nn=false ref=.", "b pk=true nn=false ref=."},
	} {
		if got := columnsOf(f, table); !slices.Equal(got, want) {
			t.Errorf("%s columns\n got %q\nwant %q", table, got, want)
		}
	}
}

const drizzleQueriesTS = `import { users, lookups } from './schema'
export async function list() {
  return db.select().from(users).innerJoin(lookups, eq(users.pk, lookups.userPk))
}
export async function save(u: any) {
  await db.insert(users).values(u)
  await db.update(users).set(u).where(eq(users.pk, u.pk))
}
export async function drop(pk: number) {
  return tx.delete(lookups).where(eq(lookups.pk, pk))
}
export type User = typeof users.$inferSelect
type Row = InferSelectModel<typeof lookups>
export async function read() {
  const one = await db.query.users.findFirst()
  return [one, check(users)]
}
`

func TestDrizzleOps(t *testing.T) {
	f := analyzeSnippet(t, "queries.ts", drizzleQueriesTS)
	sym := map[string]int32{}
	for i, s := range f.symbols {
		sym[s.qual] = int32(i)
	}
	for _, c := range []struct {
		name, fn string
		want     []string
	}{
		{"users", "list", []string{"select"}},
		{"lookups", "list", []string{"select"}},
		{"users", "save", []string{"insert", "update"}},
		{"lookups", "drop", []string{"delete"}},
		{"users", "read", nil}, // check(users): a use without a query op
	} {
		if got := f.refOps[refUse{c.name, sym[c.fn]}]; !slices.Equal(got, c.want) {
			t.Errorf("%s in %s: ops %v, want %v", c.name, c.fn, got, c.want)
		}
	}
	for _, name := range []string{"users", "lookups"} {
		for _, o := range f.refs[name] {
			if o >= 0 && (f.symbols[o].qual == "User" || f.symbols[o].qual == "Row") {
				t.Errorf("type use of %s counted as a use by %s", name, f.symbols[o].qual)
			}
		}
	}
	if len(f.relQueries) != 1 || f.relQueries[0].name != "users" || f.relQueries[0].op != "select" || f.relQueries[0].sym != sym["read"] {
		t.Errorf("relational queries: %+v", f.relQueries)
	}
}

// A function that looks a row up and inserts it when missing keeps both db
// edges: one per query op, not one per table.
func TestDedupeEdgesKeepsEachDBOp(t *testing.T) {
	to := symRef{file: 1, sym: 0}
	db := func(op string) edgeRow {
		return edgeRow{fromFile: 0, fromSym: 2, toFileID: 9, to: to, kind: "db", detail: map[string]any{"table": "patients", "op": op}}
	}
	got := dedupeEdges([]edgeRow{db("select"), db("insert"), db("select"), db("insert")})
	var ops []string
	for _, e := range got {
		ops = append(ops, e.detail["op"].(string))
	}
	if !slices.Equal(ops, []string{"select", "insert"}) {
		t.Errorf("db edges kept %v, want [select insert]", ops)
	}
}

// Columns several tables share are often a const object spread into each
// table ({ ...common, own: … }); its columns belong to every such table.
const drizzleSpreadTS = `import { pgTable, bigint, varchar, integer } from 'drizzle-orm/pg-core'
const base = {
  pk: bigint('pk', { mode: 'number' }).primaryKey(),
} as const
const lineCommon = {
  ...base,
  code: varchar('code').notNull(),
  qty: integer('qty'),
} as const
export const lines = pgTable('lines', {
  ...lineCommon,
  note: varchar('note'),
  ...unknownImported,
})
export const savedLines = pgTable('saved_lines', { ...lineCommon })
`

func TestDrizzleSpreadColumns(t *testing.T) {
	f := analyzeSnippet(t, "schema.ts", drizzleSpreadTS)
	for table, want := range map[string][]string{
		"lines":       {"pk pk=true nn=false ref=.", "code pk=false nn=true ref=.", "qty pk=false nn=false ref=.", "note pk=false nn=false ref=."},
		"saved_lines": {"pk pk=true nn=false ref=.", "code pk=false nn=true ref=.", "qty pk=false nn=false ref=."},
	} {
		if got := columnsOf(f, table); !slices.Equal(got, want) {
			t.Errorf("%s columns\n got %q\nwant %q", table, got, want)
		}
	}
}
