package flow

// ownTable: a table can name the feature when the feature writes it, two or
// more of its APIs reach it themselves, or it is the one table its APIs
// reach themselves. A table one API only reads beside other tables is a
// lookup on the way (GET /me reading the user's avatar beside the user and
// the team): however few other features read it — the idf of nameByTables —
// that alone does not make it what the feature is about, and the feature's
// screens name it instead.
func ownTable(t FeatureTable, hits, near int) bool {
	return t.Write || hits >= 2 || hits == 1 && near == 1
}

// logTables are the append-only records of the code base: tables its code
// inserts into at least logMinInserts times, never updates or deletes, and
// reads less than half as often as it appends (개인정보접근이력: 9 inserts,
// 2 reads). Every feature touching personal data appends to such a table;
// it is not what any of them is about.
func (ix *index) logTables() map[string]bool {
	ix.logOnce.Do(func() {
		type ops struct{ ins, sel, upd int }
		by := map[string]*ops{}
		for _, list := range ix.dbByFile {
			for _, d := range list {
				tf := ix.files[d.tableFile]
				if tf == nil {
					continue
				}
				k := tableKey(tf.sourceID, d.table)
				o := by[k]
				if o == nil {
					o = &ops{}
					by[k] = o
				}
				switch d.op {
				case "insert":
					o.ins++
				case "select":
					o.sel++
				case "update", "delete", "merge":
					o.upd++
				}
			}
		}
		ix.logs = map[string]bool{}
		for k, o := range by {
			if o.ins >= logMinInserts && o.upd == 0 && 2*o.sel < o.ins {
				ix.logs[k] = true
			}
		}
	})
	return ix.logs
}

// logMinInserts: a table appended to from this many places at least
// [실측 — 개인정보접근이력 9, 단체보험조회기록 3 곳, 2026-12-16].
const logMinInserts = 3
