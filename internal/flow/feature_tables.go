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
