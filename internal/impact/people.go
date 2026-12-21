package impact

import (
	"context"
	"database/sql"
	"fmt"
	"sort"
	"strings"
	"time"
)

// AskPerson is an owner of the affected files (DESIGN §6.2 L7 askPeople),
// computed from history ownership metrics, not by a model.
type AskPerson struct {
	IdentityID  string  `json:"identityId"`
	DisplayName string  `json:"displayName"`
	Share       float64 `json:"share"` // mean ownership share over the files with owners
	Files       int     `json:"files"` // affected files this identity owns part of
	Window      string  `json:"window"`
	// Why this person, beyond the share: their last commit to the affected
	// files and how many commits they made there within Window.
	LastAt  string `json:"lastAt,omitempty"`
	Commits int    `json:"commits,omitempty"`
	// OnRecord: the changed files have no history of their own, so this is
	// an owner on record of their component, not someone who changed them.
	OnRecord bool `json:"onRecord,omitempty"`
}

// RecentWindow is the period of "recently changed" — the first ownership
// window tried, the same period the feature page counts (flow.RecentDays).
const RecentWindow = "90d"

// Ownership windows tried in order and the number of people kept.
var peopleWindows = []string{RecentWindow, "365d", "all"}

const (
	maxPeople  = 3
	inChunk    = 400
	shareRound = 1000
)

// askPeople sums each identity's ownership share over the changed and
// reached files (metrics name ownership, subject "<source>:<path>") and
// returns the top three; the first window with any owner wins.
func askPeople(ctx context.Context, db *sql.DB, g Graph) ([]AskPerson, error) {
	subjects := map[string]bool{}
	for _, n := range append(append([]Node{}, g.Seeds...), g.Nodes...) {
		subjects[n.SourceID+":"+n.Path] = true
	}
	keys := make([]string, 0, len(subjects))
	for k := range subjects {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, window := range peopleWindows {
		people, err := ownersIn(ctx, db, keys, window)
		if err != nil {
			return nil, err
		}
		if len(people) > 0 {
			return people, lastTouch(ctx, db, keys, people)
		}
	}
	return []AskPerson{}, nil
}

// RecentPeople are the people who changed the subjects ("<source>:<path>")
// within RecentWindow — the owners askPeople would try first — with their
// last commit and commit count there; none when nobody changed them lately.
func RecentPeople(ctx context.Context, db *sql.DB, subjects []string) ([]AskPerson, error) {
	if len(subjects) == 0 {
		return []AskPerson{}, nil
	}
	people, err := ownersIn(ctx, db, subjects, RecentWindow)
	if err != nil || len(people) == 0 {
		return people, err
	}
	return people, lastTouch(ctx, db, subjects, people)
}

func ownersIn(ctx context.Context, db *sql.DB, subjects []string, window string) ([]AskPerson, error) {
	byID := map[string]*AskPerson{}
	owned := map[string]bool{} // subjects with any owner
	for start := 0; start < len(subjects); start += inChunk {
		chunk := subjects[start:min(start+inChunk, len(subjects))]
		args := []any{window}
		for _, s := range chunk {
			args = append(args, s)
		}
		rows, err := db.QueryContext(ctx, `SELECT m.subject_id, json_extract(m.params_json, '$.identity'), m.value, COALESCE(i.display_name, '')
			FROM metrics m LEFT JOIN identities i ON i.id = json_extract(m.params_json, '$.identity')
			WHERE m.name = 'ownership' AND m.window = ? AND m.subject_id IN (`+strings.TrimSuffix(strings.Repeat("?,", len(chunk)), ",")+`)`, args...)
		if err != nil {
			return nil, fmt.Errorf("ownership of affected files: %w", err)
		}
		if err := addOwners(rows, byID, owned, window); err != nil {
			return nil, err
		}
	}
	out := make([]AskPerson, 0, len(byID))
	for _, p := range byID {
		p.Share = float64(int(p.Share/float64(len(owned))*shareRound+0.5)) / shareRound
		out = append(out, *p)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Share != out[j].Share {
			return out[i].Share > out[j].Share
		}
		return out[i].IdentityID < out[j].IdentityID
	})
	return out[:min(maxPeople, len(out))], nil
}

func addOwners(rows *sql.Rows, byID map[string]*AskPerson, owned map[string]bool, window string) error {
	defer rows.Close()
	for rows.Next() {
		var subject, name string
		var identity sql.NullString
		var share float64
		if err := rows.Scan(&subject, &identity, &share, &name); err != nil {
			return err
		}
		if !identity.Valid || identity.String == "" {
			continue
		}
		owned[subject] = true
		p, ok := byID[identity.String]
		if !ok {
			if name == "" {
				name = identity.String
			}
			p = &AskPerson{IdentityID: identity.String, DisplayName: name, Window: window}
			byID[identity.String] = p
		}
		p.Share += share
		p.Files++
	}
	return rows.Err()
}

// sinceOf is the first day of an ownership window ("90d" → 90 days ago;
// "all" → the beginning), as an RFC 3339 prefix authored_at compares with.
func sinceOf(window string) string {
	var days int
	if _, err := fmt.Sscanf(window, "%dd", &days); err != nil || days <= 0 {
		return ""
	}
	return time.Now().UTC().AddDate(0, 0, -days).Format("2006-01-02")
}

// lastTouch fills each person's last commit date and commit count over the
// subjects within their ownership window.
func lastTouch(ctx context.Context, db *sql.DB, subjects []string, people []AskPerson) error {
	for i := range people {
		for start := 0; start < len(subjects); start += inChunk {
			chunk := subjects[start:min(start+inChunk, len(subjects))]
			args := []any{sinceOf(people[i].Window), people[i].IdentityID}
			for _, s := range chunk {
				args = append(args, s)
			}
			var last sql.NullString
			var n int
			err := db.QueryRowContext(ctx, `SELECT MAX(c.authored_at), COUNT(DISTINCT CASE WHEN c.authored_at >= ? THEN c.sha END) FROM commit_files f
				JOIN commits c ON c.source_id = f.source_id AND c.sha = f.sha
				WHERE c.author_identity = ? AND f.source_id || ':' || f.path IN (`+strings.TrimSuffix(strings.Repeat("?,", len(chunk)), ",")+`)`, args...).Scan(&last, &n)
			if err != nil {
				return fmt.Errorf("last commit of %s: %w", people[i].IdentityID, err)
			}
			if last.Valid && last.String > people[i].LastAt {
				people[i].LastAt = last.String
			}
			people[i].Commits += n
		}
	}
	return nil
}

// FileOwners are the owners of each subject ("<source id>:<path>") on its
// own, the biggest share first (at most limit): one batched read per window
// for every subject at once, each subject taking the first window (recent
// first) where it has any owner. The affected-places list of the impact
// question screen puts them beside every place (2026-12-11 owner: "누구누구랑
// 얘길 해봐야 하지?").
func FileOwners(ctx context.Context, db *sql.DB, subjects []string, limit int) (map[string][]AskPerson, error) {
	out := map[string][]AskPerson{}
	left := append([]string{}, subjects...)
	for _, window := range peopleWindows {
		if len(left) == 0 {
			break
		}
		found := map[string][]AskPerson{}
		for start := 0; start < len(left); start += inChunk {
			chunk := left[start:min(start+inChunk, len(left))]
			args := []any{window}
			for _, s := range chunk {
				args = append(args, s)
			}
			rows, err := db.QueryContext(ctx, `SELECT m.subject_id, json_extract(m.params_json, '$.identity'), m.value, COALESCE(i.display_name, '')
				FROM metrics m LEFT JOIN identities i ON i.id = json_extract(m.params_json, '$.identity')
				WHERE m.name = 'ownership' AND m.window = ? AND m.subject_id IN (`+strings.TrimSuffix(strings.Repeat("?,", len(chunk)), ",")+`)`, args...)
			if err != nil {
				return nil, fmt.Errorf("ownership of affected places: %w", err)
			}
			if err := scanFileOwners(rows, found, window); err != nil {
				return nil, err
			}
		}
		var next []string
		for _, s := range left {
			people := found[s]
			if len(people) == 0 {
				next = append(next, s)
				continue
			}
			sort.SliceStable(people, func(i, j int) bool {
				if people[i].Share != people[j].Share {
					return people[i].Share > people[j].Share
				}
				return people[i].IdentityID < people[j].IdentityID
			})
			out[s] = people[:min(limit, len(people))]
		}
		left = next
	}
	return out, nil
}

func scanFileOwners(rows *sql.Rows, found map[string][]AskPerson, window string) error {
	defer rows.Close()
	for rows.Next() {
		var subject, name string
		var identity sql.NullString
		var share float64
		if err := rows.Scan(&subject, &identity, &share, &name); err != nil {
			return err
		}
		if !identity.Valid || identity.String == "" {
			continue
		}
		if name == "" {
			name = identity.String
		}
		found[subject] = append(found[subject], AskPerson{IdentityID: identity.String, DisplayName: name, Share: share, Files: 1, Window: window})
	}
	return rows.Err()
}
