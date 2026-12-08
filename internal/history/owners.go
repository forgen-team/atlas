package history

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
)

// Owners returns the churn, owners and knowledge-island windows of a file
// or directory (path inside the repository) in each matching source.
func Owners(ctx context.Context, db *sql.DB, source, path string) ([]PathOwners, error) {
	subs, names, err := subjects(ctx, db, source, path)
	if err != nil {
		return nil, err
	}
	people, err := displayNames(ctx, db)
	if err != nil {
		return nil, err
	}
	rows, err := db.QueryContext(ctx, `SELECT subject_id, name, window, value, params_json FROM metrics
		WHERE name IN ('churn', 'ownership', 'knowledge_island') AND subject_id IN (`+placeholders(len(subs))+`)
		ORDER BY subject_id, window, name, value DESC`, subs...)
	if err != nil {
		return nil, fmt.Errorf("owners: %w", err)
	}
	defer rows.Close()
	bySubject := map[string]*PathOwners{}
	out := []PathOwners{}
	for rows.Next() {
		var subj, name, window, params string
		var value float64
		if err := rows.Scan(&subj, &name, &window, &value, &params); err != nil {
			return nil, err
		}
		po := bySubject[subj]
		if po == nil {
			sid, p := splitSubject(subj)
			po = &PathOwners{Source: names[sid], Path: p, Churn: map[string]int{}, Owners: map[string][]Owner{}, Islands: []string{}}
			bySubject[subj] = po
		}
		if err := po.add(name, window, value, params, people); err != nil {
			return nil, err
		}
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	for _, s := range subs {
		if po := bySubject[s.(string)]; po != nil {
			out = append(out, *po)
		}
	}
	return out, nil
}

func (po *PathOwners) add(name, window string, value float64, params string, people map[string]string) error {
	switch name {
	case "churn":
		po.Churn[window] = int(value)
	case "knowledge_island":
		po.Islands = append(po.Islands, window)
	case "ownership":
		var p struct {
			Identity string `json:"identity"`
			Commits  int    `json:"commits"`
		}
		if err := json.Unmarshal([]byte(params), &p); err != nil {
			return fmt.Errorf("ownership params: %w", err)
		}
		po.Owners[window] = append(po.Owners[window], Owner{IdentityID: p.Identity, DisplayName: people[p.Identity], Share: value, Commits: p.Commits})
	}
	return nil
}

// Coupled returns the files changed together with path in window, most often first.
func Coupled(ctx context.Context, db *sql.DB, source, path, window string) ([]Coupling, error) {
	subs, names, err := subjects(ctx, db, source, path)
	if err != nil {
		return nil, err
	}
	in := placeholders(len(subs))
	args := append([]any{window}, subs...)
	rows, err := db.QueryContext(ctx, `SELECT a_path, b_path, support, confidence FROM couplings
		WHERE window = ? AND (a_path IN (`+in+`) OR b_path IN (`+in+`)) ORDER BY support DESC, confidence DESC, a_path, b_path`,
		append(args, subs...)...)
	if err != nil {
		return nil, fmt.Errorf("couplings: %w", err)
	}
	defer rows.Close()
	asked := map[string]bool{}
	for _, s := range subs {
		asked[s.(string)] = true
	}
	out := []Coupling{}
	for rows.Next() {
		var a, b string
		c := Coupling{Window: window}
		if err := rows.Scan(&a, &b, &c.Support, &c.Confidence); err != nil {
			return nil, err
		}
		if !asked[a] {
			a, b = b, a
		}
		sid, p := splitSubject(a)
		_, with := splitSubject(b)
		c.Source, c.Path, c.With = names[sid], p, with
		out = append(out, c)
	}
	return out, rows.Err()
}
