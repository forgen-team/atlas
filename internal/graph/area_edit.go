package graph

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/forgen-team/atlas/internal/id"
)

// People's area edits (재설계 §3-7): pin a component to an area, unpin it,
// rename or confirm an area, make a new one. Each takes effect at once —
// the component's area_id changes here — and the next graph run keeps it
// (area_pins, areas.confirmed; groupAreas).

var (
	// ErrAreaNotFound: no area with that id.
	ErrAreaNotFound = errors.New("area not found")
	// ErrBadAreaName: an empty or over-long name.
	ErrBadAreaName = errors.New("area name must be 1–40 characters")
	// ErrAreaNameTaken: another area has that name.
	ErrAreaNameTaken = errors.New("another area has that name")
	// ErrBadAreaField: a role over maxAreaRole, an unknown band or an order out of range.
	ErrBadAreaField = errors.New("area role must be at most 80 characters, band core|support|foundation|'' and order 0–99")
)

const (
	maxAreaName = 40
	maxAreaRole = 80
	maxAreaOrd  = 99
)

// Bands of the product map (재설계 atlas.md §8-3): the core flow line (주문 하루),
// the areas helping it (돕는 일) and the shared base, which is no business area.
const (
	BandNone       = ""
	BandCore       = "core"
	BandSupport    = "support"
	BandFoundation = "foundation"
)

// AreaEdit changes an area: a new name, role, band or order (each confirms
// it — an unconfirmed area is rebuilt from its token on the next run) and/or confirmed.
type AreaEdit struct {
	Name      *string `json:"name"`
	Confirmed *bool   `json:"confirmed"`
	Role      *string `json:"role"`
	Band      *string `json:"band"`
	Order     *int    `json:"order"`
}

// check trims the role and refuses fields out of range.
func (e *AreaEdit) check() error {
	if e.Role != nil {
		r := strings.TrimSpace(*e.Role)
		if utf8.RuneCountInString(r) > maxAreaRole {
			return ErrBadAreaField
		}
		e.Role = &r
	}
	if e.Band != nil && !validBand(*e.Band) {
		return ErrBadAreaField
	}
	if e.Order != nil && (*e.Order < 0 || *e.Order > maxAreaOrd) {
		return ErrBadAreaField
	}
	return nil
}

func validBand(b string) bool {
	return b == BandNone || b == BandCore || b == BandSupport || b == BandFoundation
}

// PinArea puts the component in the area and records it as a person's
// choice; the area the graph gave it is kept for UnpinArea.
func PinArea(ctx context.Context, db *sql.DB, componentID, areaID string) error {
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	var ws, prevArea, prevBasis string
	if err := tx.QueryRowContext(ctx, `SELECT workspace_id, COALESCE(area_id, ''), area_basis FROM components WHERE id = ?`, componentID).
		Scan(&ws, &prevArea, &prevBasis); errors.Is(err, sql.ErrNoRows) {
		return fmt.Errorf("%w: %s", ErrNotFound, componentID)
	} else if err != nil {
		return err
	}
	if err := areaExists(ctx, tx, areaID); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO area_pins (component_id, workspace_id, area_id, pinned_at, prev_area_id, prev_area_basis)
		VALUES (?, ?, ?, ?, ?, ?) ON CONFLICT (component_id) DO UPDATE SET area_id = excluded.area_id, pinned_at = excluded.pinned_at`,
		componentID, ws, areaID, id.Now(), prevArea, prevBasis); err != nil {
		return fmt.Errorf("pin area: %w", err)
	}
	if _, err := tx.ExecContext(ctx, `UPDATE components SET area_id = ?, area_basis = ? WHERE id = ?`, areaID, BasisPin, componentID); err != nil {
		return err
	}
	return tx.Commit()
}

// UnpinArea drops the person's choice and gives the component back the
// area the graph had given it (none if that area is gone); the next graph
// run decides again.
func UnpinArea(ctx context.Context, db *sql.DB, componentID string) error {
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	var prevArea, prevBasis string
	err = tx.QueryRowContext(ctx, `SELECT p.prev_area_id, p.prev_area_basis FROM area_pins p
		WHERE p.component_id = ? AND EXISTS (SELECT 1 FROM areas a WHERE a.id = p.prev_area_id)`, componentID).Scan(&prevArea, &prevBasis)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM area_pins WHERE component_id = ?`, componentID); err != nil {
		return fmt.Errorf("unpin area: %w", err)
	}
	res, err := tx.ExecContext(ctx, `UPDATE components SET area_id = NULLIF(?, ''), area_basis = ? WHERE id = ? AND area_basis = ?`,
		prevArea, prevBasis, componentID, BasisPin)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		if err := tx.QueryRowContext(ctx, `SELECT 1 FROM components WHERE id = ?`, componentID).Scan(new(int)); errors.Is(err, sql.ErrNoRows) {
			return fmt.Errorf("%w: %s", ErrNotFound, componentID)
		}
	}
	return tx.Commit()
}

// UpdateArea renames, describes, places and/or (un)confirms an area.
func UpdateArea(ctx context.Context, db *sql.DB, areaID string, e AreaEdit) (Area, error) {
	if err := e.check(); err != nil {
		return Area{}, err
	}
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return Area{}, err
	}
	defer func() { _ = tx.Rollback() }()
	if err := areaExists(ctx, tx, areaID); err != nil {
		return Area{}, err
	}
	if err := placeArea(ctx, tx, areaID, e); err != nil {
		return Area{}, err
	}
	if e.Name != nil {
		name, err := areaName(ctx, tx, *e.Name, areaID)
		if err != nil {
			return Area{}, err
		}
		if _, err := tx.ExecContext(ctx, `UPDATE areas SET name = ?, confirmed = 1 WHERE id = ?`, name, areaID); err != nil {
			return Area{}, err
		}
	}
	if e.Confirmed != nil {
		if _, err := tx.ExecContext(ctx, `UPDATE areas SET confirmed = ? WHERE id = ?`, *e.Confirmed, areaID); err != nil {
			return Area{}, err
		}
	}
	a, err := readArea(ctx, tx, areaID)
	if err != nil {
		return Area{}, err
	}
	return a, tx.Commit()
}

// placeArea writes the role, band and order an edit gives (each confirms the area).
func placeArea(ctx context.Context, tx *sql.Tx, areaID string, e AreaEdit) error {
	set := func(col string, v any) error {
		_, err := tx.ExecContext(ctx, `UPDATE areas SET `+col+` = ?, confirmed = 1 WHERE id = ?`, v, areaID)
		return err
	}
	if e.Role != nil {
		if err := set("role", *e.Role); err != nil {
			return err
		}
	}
	if e.Band != nil {
		if *e.Band == BandCore {
			// 한 영역씩 핵심 흐름에 넣어도 SetFlow 와 같은 상한을 지킨다(지도 한 줄이 상자 폭 30px 로 쪼개지지 않게).
			var others int
			if err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM areas WHERE band = ? AND id != ?`, BandCore, areaID).Scan(&others); err != nil {
				return err
			}
			if others >= maxCoreAreas {
				return ErrCoreFull
			}
		}
		if err := set("band", *e.Band); err != nil {
			return err
		}
	}
	if e.Order != nil {
		return set("ord", *e.Order)
	}
	return nil
}

// Flow is the core flow line people confirm in 영역 정하기 (결정 18): the
// core areas in order and the areas helping them. Areas not listed that
// were core or support go back to no band; listed areas are confirmed.
type Flow struct {
	Core    []string `json:"core"`
	Support []string `json:"support"`
}

// maxCoreAreas bounds the core flow line (지도 상자 상한 15, 핵심 흐름은 그 일부).
const maxCoreAreas = 10

// ErrBadFlow: too many core areas or an area listed twice.
var ErrBadFlow = errors.New("core flow: at most 10 core areas, each area once")

// ErrCoreFull: the core flow line already holds maxCoreAreas areas (영역 하나 고치기·SetFlow 모두). It is an ErrBadFlow.
var ErrCoreFull = fmt.Errorf("%w (the core flow is full)", ErrBadFlow)

// SetFlow stores the core flow line and the helping areas in one go.
func SetFlow(ctx context.Context, db *sql.DB, f Flow) ([]Area, error) {
	seen := map[string]bool{}
	for _, id := range slices.Concat(f.Core, f.Support) {
		if seen[id] {
			return nil, ErrBadFlow
		}
		seen[id] = true
	}
	if len(f.Core) > maxCoreAreas {
		return nil, ErrCoreFull
	}
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback() }()
	for id := range seen {
		if err := areaExists(ctx, tx, id); err != nil {
			return nil, err
		}
	}
	if _, err := tx.ExecContext(ctx, `UPDATE areas SET band = '', ord = 0 WHERE band IN ('core', 'support')`); err != nil {
		return nil, err
	}
	for i, id := range f.Core {
		if _, err := tx.ExecContext(ctx, `UPDATE areas SET band = 'core', ord = ?, confirmed = 1 WHERE id = ?`, i+1, id); err != nil {
			return nil, err
		}
	}
	for _, id := range f.Support {
		if _, err := tx.ExecContext(ctx, `UPDATE areas SET band = 'support', ord = 0, confirmed = 1 WHERE id = ?`, id); err != nil {
			return nil, err
		}
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return Areas(ctx, db)
}

// CreateArea makes a confirmed area a person named (to pin components to);
// its id is the one the graph would give that name (unless a renamed area
// holds it), so a token of the same name joins it.
func CreateArea(ctx context.Context, db *sql.DB, workspaceID, name string) (Area, error) {
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return Area{}, err
	}
	defer func() { _ = tx.Rollback() }()
	name, err = areaName(ctx, tx, name, "")
	if err != nil {
		return Area{}, err
	}
	aid := stableID("area", name)
	if areaExists(ctx, tx, aid) == nil { // a renamed area holds the id of its old name
		aid = stableID("area", name, id.New())
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO areas (id, workspace_id, name, confirmed, rule) VALUES (?, ?, ?, 1, '')`,
		aid, workspaceID, name); err != nil {
		return Area{}, fmt.Errorf("create area: %w", err)
	}
	a, err := readArea(ctx, tx, aid)
	if err != nil {
		return Area{}, err
	}
	return a, tx.Commit()
}

// areaName trims and checks a name no other area (but self) has.
func areaName(ctx context.Context, tx *sql.Tx, raw, self string) (string, error) {
	name := strings.TrimSpace(raw)
	if name == "" || utf8.RuneCountInString(name) > maxAreaName {
		return "", ErrBadAreaName
	}
	var other string
	err := tx.QueryRowContext(ctx, `SELECT id FROM areas WHERE name = ? AND id <> ? LIMIT 1`, name, self).Scan(&other)
	switch {
	case err == nil:
		return "", ErrAreaNameTaken
	case errors.Is(err, sql.ErrNoRows):
		return name, nil
	}
	return "", err
}

func areaExists(ctx context.Context, tx *sql.Tx, areaID string) error {
	err := tx.QueryRowContext(ctx, `SELECT 1 FROM areas WHERE id = ?`, areaID).Scan(new(int))
	if errors.Is(err, sql.ErrNoRows) {
		return fmt.Errorf("%w: %s", ErrAreaNotFound, areaID)
	}
	return err
}

func readArea(ctx context.Context, tx *sql.Tx, areaID string) (Area, error) {
	return scanArea(tx.QueryRowContext(ctx, `SELECT `+areaColumns+` FROM areas WHERE id = ?`, areaID))
}

const areaColumns = `id, name, rule, confirmed, role, band, ord`

func scanArea(row interface{ Scan(...any) error }) (Area, error) {
	var a Area
	err := row.Scan(&a.ID, &a.Name, &a.Rule, &a.Confirmed, &a.Role, &a.Band, &a.Order)
	return a, err
}
