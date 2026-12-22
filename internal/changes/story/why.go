package story

import (
	"context"
	"os"

	"github.com/forgen-team/atlas/internal/changes"
	"github.com/forgen-team/atlas/internal/connector/git"
	"github.com/forgen-team/atlas/internal/narrate"
)

// subjectsMax bounds the commit subjects of one repository of an item.
const subjectsMax = 6

// weekOf keeps the week's commit range of each repository.
func (s *snaps) weekOf(n changes.WeekNote) {
	for _, r := range n.Repos {
		s.ranges[r.Repo] = [2]string{r.From, r.To}
	}
}

// subjects are the subjects of the week's commits of repo that touched
// paths: why they changed, as the people who changed them said. Nil where
// the repository is not checked out (the server) or git fails — the item is
// then written from its code alone.
func (s *snaps) subjects(ctx context.Context, repo string, paths []string) []string {
	if s.dirs == nil {
		s.dirs = map[string]string{}
		if list, err := git.List(ctx, s.db); err == nil {
			for _, src := range list {
				if st, err := os.Stat(src.Path); err == nil && st.IsDir() {
					s.dirs[src.Name] = src.Path
				}
			}
		}
	}
	dir, rng := s.dirs[repo], s.ranges[repo]
	// without the week's first commit the range would be the whole history:
	// subjects of other weeks are not why this week changed
	if dir == "" || rng[0] == "" || rng[1] == "" {
		return nil
	}
	list, err := git.Subjects(ctx, dir, rng[0], rng[1], paths, subjectsMax)
	if err != nil {
		return nil
	}
	return list
}

// purpose is what the feature is for, from the explanation atlas wrote of
// it ("" when there is none yet).
func (s *snaps) purpose(ctx context.Context, feature string) string {
	ex, err := narrate.FeatureExplanationOf(ctx, s.db, feature)
	if err != nil || ex == nil {
		return ""
	}
	return ex.Summary
}
