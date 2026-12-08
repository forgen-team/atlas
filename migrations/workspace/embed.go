// Package workspace embeds the SQL files applied to each workspace database
// (<DATA_DIR>/workspaces/<id>.db, design D7) by store.Migrate. The app
// database (atlas.db) keeps its own files in the parent package.
package workspace

import "embed"

//go:embed *.sql
var Files embed.FS
