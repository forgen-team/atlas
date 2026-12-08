// Package fullcopy tells whether a workspace database is a read-only full
// copy received from the Mac (the server side of internal/fullsync, built
// with -tags witems). The read features check it in every build: a
// standalone app never receives a copy, so there it is always false.
package fullcopy

import (
	"context"
	"database/sql"
	"errors"

	"github.com/forgen-team/atlas/internal/evidence"
)

// Settings keys written on a received copy.
const (
	KeySHA256     = "fullcopy.sha256"
	KeySize       = "fullcopy.size"
	KeyReceivedAt = "fullcopy.received_at"
	KeyUploadID   = "fullcopy.upload_id"
	// KeyMacConsent is "1" on a copy whose Mac had a valid egress consent
	// (the consent itself is removed): the copy can tell that the Mac
	// narrates in the background (narrate.AutoNarrate).
	KeyMacConsent = "copy.mac_consent"
)

// IsFull reports whether db is a full copy received from the Mac.
func IsFull(ctx context.Context, db evidence.DB) (bool, error) {
	v, err := Setting(ctx, db, KeySHA256)
	return v != "", err
}

// MacConsent reports whether db is a copy whose Mac had a valid consent.
func MacConsent(ctx context.Context, db evidence.DB) (bool, error) {
	v, err := Setting(ctx, db, KeyMacConsent)
	return v == "1", err
}

// Setting reads one settings value ("" when it is not set).
func Setting(ctx context.Context, db evidence.DB, key string) (string, error) {
	var v string
	err := db.QueryRowContext(ctx, `SELECT value FROM settings WHERE key = ?`, key).Scan(&v)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	return v, err
}
