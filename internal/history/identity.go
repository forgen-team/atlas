package history

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"unicode"

	"github.com/forgen-team/atlas/internal/id"
)

// Alias systems of git authors.
const (
	AliasEmail = "git_email"
	AliasName  = "git_name" // value is the normalized name (normName)
)

// resolver maps git authors to identities: the same email is the same
// identity; an unknown email whose normalized name is already known joins
// that identity (a suggestion: identities stay confirmed = 0 until a person
// confirms them). Each (email, name) pair is looked up once per job.
type resolver struct {
	workspaceID string
	seen        map[string]string // email + "\x00" + normalized name → identity
	nameMerges  int
}

func newResolver(workspaceID string) *resolver {
	return &resolver{workspaceID: workspaceID, seen: map[string]string{}}
}

// normName lowercases and keeps only letters and digits ("Kim, Alice" and
// "kim.alice" differ; "Alice Kim" and "alice.kim" are the same).
func normName(s string) string {
	var b strings.Builder
	for _, r := range strings.ToLower(s) {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			b.WriteRune(r)
		}
	}
	return b.String()
}

// NormName is the name key identities are merged on (other packages match
// people from pull requests and issue trackers with the same rule).
func NormName(s string) string { return normName(s) }

// resolve returns the identity id of an author, creating it when unknown.
func (r *resolver) resolve(ctx context.Context, tx *sql.Tx, email, name string) (string, error) {
	key := email + "\x00" + normName(name)
	if idn, ok := r.seen[key]; ok {
		return idn, nil
	}
	idn, err := r.find(ctx, tx, email, normName(name))
	if err != nil {
		return "", err
	}
	if idn == "" {
		idn = id.New()
		display := name
		if display == "" {
			display, _, _ = strings.Cut(email, "@")
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO identities (id, workspace_id, display_name, confirmed) VALUES (?, ?, ?, 0)`,
			idn, r.workspaceID, display); err != nil {
			return "", fmt.Errorf("insert identity: %w", err)
		}
	}
	if err := r.addAlias(ctx, tx, idn, AliasEmail, email); err != nil {
		return "", err
	}
	if err := r.addAlias(ctx, tx, idn, AliasName, normName(name)); err != nil {
		return "", err
	}
	r.seen[key] = idn
	return idn, nil
}

// find looks the author up by email, then by normalized name ("" = unknown).
func (r *resolver) find(ctx context.Context, tx *sql.Tx, email, name string) (string, error) {
	if idn, err := aliasOwner(ctx, tx, AliasEmail, email); idn != "" || err != nil {
		return idn, err
	}
	idn, err := aliasOwner(ctx, tx, AliasName, name)
	if idn != "" {
		r.nameMerges++
	}
	return idn, err
}

func aliasOwner(ctx context.Context, tx *sql.Tx, system, value string) (string, error) {
	if value == "" {
		return "", nil
	}
	var idn string
	err := tx.QueryRowContext(ctx, `SELECT identity_id FROM identity_aliases WHERE system = ? AND value = ?`, system, value).Scan(&idn)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	if err != nil {
		return "", fmt.Errorf("find alias: %w", err)
	}
	return idn, nil
}

// addAlias records an alias unless the value already belongs to an identity
// (a name shared by two identities stays with the first one).
func (r *resolver) addAlias(ctx context.Context, tx *sql.Tx, identityID, system, value string) error {
	if value == "" {
		return nil
	}
	if _, err := tx.ExecContext(ctx, `INSERT OR IGNORE INTO identity_aliases (identity_id, system, value) VALUES (?, ?, ?)`,
		identityID, system, value); err != nil {
		return fmt.Errorf("insert alias: %w", err)
	}
	return nil
}
