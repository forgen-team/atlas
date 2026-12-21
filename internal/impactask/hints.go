package impactask

import (
	"context"
	"database/sql"
	"errors"
	"log"
	"os"

	"github.com/forgen-team/atlas/internal/embed"
)

// Hints are the symbols nearest to the question by meaning (internal/embed),
// for impact.Input.HintSymbolIDs: the analysis walks them after the main
// result and folds all they reach under "더 보기". The rule-based targets
// (Find) stay the starting points. No server, no embeddings or an error
// gives none — the question goes on without them.
func Hints(ctx context.Context, db *sql.DB, question string) []int64 {
	ids, err := embed.Nearest(ctx, db, embed.FromEnv(os.Getenv), question, embed.DefaultK)
	if err != nil && !errors.Is(err, embed.ErrUnavailable) {
		log.Printf("impactask: hints: %v", err)
	}
	return ids
}
