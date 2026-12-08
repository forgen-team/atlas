package ask

import (
	"context"
	"database/sql"

	"github.com/forgen-team/atlas/internal/terms"
)

// ConceptsFor reads a question the way BuildPack does: with the workspace's
// term cards and document glosses (internal/terms).
func ConceptsFor(ctx context.Context, db *sql.DB, question string) ([]Concept, error) {
	x, err := terms.Load(ctx, db)
	if err != nil {
		return nil, err
	}
	return x.Concepts(question), nil
}
