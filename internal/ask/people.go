package ask

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/forgen-team/atlas/internal/evidence"
	"github.com/forgen-team/atlas/internal/flow"
)

// 답이 다루는 기능의 챙길 사람(최근 30일 그 기능 파일에 커밋한 사람)을 근거로 넣는다.
// 화면의 사람 카드에는 이름이 있는데 답은 "이름으로 답할 수 없다"고 하면 둘이 어긋난다.

const peopleItems = 3

// peopleItems are commit evidence of the people to tell about the feature
// of the chain start: each person's latest commit to the feature's files.
func (s searcher) peopleItems(ctx context.Context, features []flow.Feature, start string, score int) ([]Item, error) {
	i := slices.IndexFunc(features, func(f flow.Feature) bool {
		return slices.ContainsFunc(f.Routes, func(r flow.FeatureRoute) bool { return r.Key == start })
	})
	if i < 0 || len(features[i].Files) == 0 {
		return nil, nil
	}
	f := features[i]
	var out []Item
	for _, p := range f.People {
		if p.Commits == 0 || len(out) >= peopleItems {
			continue
		}
		ev, ok, err := s.latestCommit(ctx, f, p)
		if err != nil {
			return nil, err
		}
		if ok {
			out = append(out, Item{Source: SourceItem, Score: score - len(out), Evidence: ev})
		}
	}
	return out, nil
}

// latestCommit is p's latest commit (last 30 days) to f's files as evidence.
func (s searcher) latestCommit(ctx context.Context, f flow.Feature, p flow.FeaturePerson) (evidence.Evidence, bool, error) {
	args := []any{p.Name}
	keys := make([]string, 0, len(f.Files))
	for _, k := range f.Files {
		keys = append(keys, "?")
		args = append(args, k)
	}
	var src, sha, msg, at string
	err := s.db.QueryRowContext(ctx, `SELECT c.source_id, c.sha, c.message, c.authored_at FROM commit_files cf
		JOIN commits c ON c.source_id = cf.source_id AND c.sha = cf.sha
		JOIN identities i ON i.id = c.author_identity
		JOIN sources so ON so.id = cf.source_id
		WHERE i.display_name = ? AND so.name || ':' || cf.path IN (`+strings.Join(keys, ",")+`)
		AND c.is_merge = 0 AND c.authored_at >= strftime('%Y-%m-%dT%H:%M:%SZ', 'now', '-30 days')
		ORDER BY c.authored_at DESC LIMIT 1`, args...).Scan(&src, &sha, &msg, &at)
	if errors.Is(err, sql.ErrNoRows) {
		return evidence.Evidence{}, false, nil
	}
	if err != nil {
		return evidence.Evidence{}, false, fmt.Errorf("ask: people commit: %w", err)
	}
	subject, _, _ := strings.Cut(strings.TrimSpace(msg), "\n")
	ev := evidence.Evidence{WorkspaceID: s.ws, Kind: evidence.KindCommit, SourceID: src, Locator: evidence.Locator{Commit: sha},
		Quote: fmt.Sprintf("Person to tell about %s: %s (%d commits to its files in the last 30 days). Latest commit: %s",
			f.Name, p.Name, p.Commits, subject),
		Anchor: evidence.Anchor{ContentVersion: sha}, DerivedFrom: "history", State: evidence.StateLive, CapturedAt: at}
	// Not saved here: a pack only reads (atlas mcp opens the workspace
	// read-only), and a card saves what it cites (saveEvidence).
	return ev, true, nil
}
