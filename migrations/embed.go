// Package migrations embeds the SQL files applied by store.Migrate.
package migrations

import "embed"

//go:embed *.sql
var Files embed.FS
