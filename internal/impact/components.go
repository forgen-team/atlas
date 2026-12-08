package impact

import (
	"context"
	"database/sql"
	"fmt"
	"strings"
)

// componentIndex maps a file to its component by the longest path prefix of
// component_files in the same source. An empty table maps nothing.
type componentIndex struct {
	bySource map[string][]componentPrefix
}

type componentPrefix struct {
	prefix, name string
}

func loadComponents(ctx context.Context, db *sql.DB) (*componentIndex, error) {
	idx := &componentIndex{bySource: map[string][]componentPrefix{}}
	rows, err := db.QueryContext(ctx, `SELECT cf.source_id, cf.path_prefix, c.name FROM component_files cf
		JOIN components c ON c.id = cf.component_id ORDER BY cf.source_id, length(cf.path_prefix) DESC, cf.path_prefix`)
	if err != nil {
		return nil, fmt.Errorf("load components: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		var src string
		var p componentPrefix
		if err := rows.Scan(&src, &p.prefix, &p.name); err != nil {
			return nil, err
		}
		p.prefix = strings.Trim(p.prefix, "/")
		idx.bySource[src] = append(idx.bySource[src], p)
	}
	return idx, rows.Err()
}

// lookup returns the component name of the file, "" when none matches.
func (c *componentIndex) lookup(sourceID, filePath string) string {
	for _, p := range c.bySource[sourceID] { // longest prefix first
		if p.prefix == "" || p.prefix == "." || filePath == p.prefix || strings.HasPrefix(filePath, p.prefix+"/") {
			return p.name
		}
	}
	return ""
}
