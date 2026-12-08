package flow

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/forgen-team/atlas/internal/filerole"
)

// erdMaterialsVersion changes when the stored materials' meaning changes
// (part of erd_materials.cache_key, so old rows are not used).
const erdMaterialsVersion = "erd1"

// erdMaterials are the relation view's computed parts: every screen and API
// row, the tables they reach and the links between them (before scoping and
// laying out). The graph stage stores them (StoreRelation).
type erdMaterials struct {
	Rows   []erdMatRow      `json:"rows"`
	Tables map[string]int64 `json:"tables"` // table id → declaring file
	Links  []ErdLink        `json:"links"`
}

type erdMatRow struct {
	ErdRow
	Col    string `json:"col"`
	FileID int64  `json:"fileId"`
}

func newErdBuilder(ix *index) *erdBuilder {
	return &erdBuilder{ix: ix, rows: map[string]*erdRow{}, tables: map[string]*file{}, certs: map[[3]string]string{}}
}

// liveBuilder computes the rows, tables and links from the full index.
func liveBuilder(ctx context.Context, db *sql.DB) (*erdBuilder, error) {
	ix, err := load(ctx, db)
	if err != nil {
		return nil, err
	}
	b := newErdBuilder(ix)
	if err := b.apis(ctx, db); err != nil {
		return nil, err
	}
	b.screens()
	return b, nil
}

// relationBuilder uses the stored materials when they were computed for
// the data ctx sees now, else computes them.
func relationBuilder(ctx context.Context, db *sql.DB) (*erdBuilder, error) {
	b, err := storedBuilder(ctx, db)
	if err != nil || b != nil {
		return b, err
	}
	return liveBuilder(ctx, db)
}

func materialsVariant(nf *filerole.Filter) string {
	if nf == nil {
		return "all"
	}
	return "code"
}

// storedBuilder is nil when no stored materials match the current index key.
func storedBuilder(ctx context.Context, db *sql.DB) (*erdBuilder, error) {
	key, nf, err := indexKey(ctx, db)
	if err != nil {
		return nil, err
	}
	ix, err := cached(cache.light, slot{db, nf == nil}, key, func() (*index, error) {
		m, err := readMaterials(ctx, db, materialsVariant(nf), key)
		if err != nil || m == nil {
			return nil, err
		}
		ix, err := buildLight(ctx, db, nf)
		if err != nil {
			return nil, err
		}
		ix.erd = m
		return ix, nil
	})
	if err != nil || ix == nil {
		return nil, err
	}
	b := fromMaterials(ix, ix.erd)
	if b == nil {
		return nil, nil
	}
	return b, nil
}

func readMaterials(ctx context.Context, db *sql.DB, variant, key string) (*erdMaterials, error) {
	var body string
	err := db.QueryRowContext(ctx, `SELECT body_json FROM erd_materials WHERE variant = ? AND cache_key = ?`,
		variant, key+"|"+erdMaterialsVersion).Scan(&body)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("erd materials: %w", err)
	}
	m := &erdMaterials{}
	if err := json.Unmarshal([]byte(body), m); err != nil {
		return nil, fmt.Errorf("erd materials: %w", err)
	}
	return m, nil
}

// fromMaterials rebuilds a builder over a light index; nil when a file the
// materials name is not in it (then the view is computed).
func fromMaterials(ix *index, m *erdMaterials) *erdBuilder {
	b := newErdBuilder(ix)
	for _, r := range m.Rows {
		f := ix.files[r.FileID]
		if f == nil {
			return nil
		}
		b.rows[r.ID] = &erdRow{ErdRow: r.ErdRow, col: r.Col, file: f}
	}
	for id, fid := range m.Tables {
		f := ix.files[fid]
		if f == nil {
			return nil
		}
		b.tables[id] = f
	}
	for _, l := range m.Links {
		b.certs[[3]string{l.From, l.To, l.Kind}] = l.Certainty
	}
	return b
}

func (b *erdBuilder) materials() erdMaterials {
	m := erdMaterials{Rows: []erdMatRow{}, Tables: map[string]int64{}, Links: []ErdLink{}}
	for _, id := range sortedKeys(b.rows) {
		r := b.rows[id]
		m.Rows = append(m.Rows, erdMatRow{ErdRow: r.ErdRow, Col: r.col, FileID: r.file.id})
	}
	for id, f := range b.tables {
		m.Tables[id] = f.id
	}
	for k, cert := range b.certs {
		m.Links = append(m.Links, ErdLink{From: k[0], To: k[1], Kind: k[2], Certainty: cert})
	}
	return m
}

// StoreRelation computes the relation view materials of the workspace's
// current data (noise left out, as the view opens) and stores them for
// GET …/flow/erd. The graph stage calls it after a run.
func StoreRelation(ctx context.Context, db *sql.DB) error {
	ctx = filerole.WithNoise(ctx, false)
	key, nf, err := indexKey(ctx, db)
	if err != nil {
		return err
	}
	ix, err := build(ctx, db, nf)
	if err != nil {
		return err
	}
	b := newErdBuilder(ix)
	if err := b.apis(ctx, db); err != nil {
		return err
	}
	b.screens()
	body, err := json.Marshal(b.materials())
	if err != nil {
		return err
	}
	_, err = db.ExecContext(ctx, `INSERT INTO erd_materials (variant, cache_key, body_json, made_at) VALUES (?, ?, ?, ?)
		ON CONFLICT (variant) DO UPDATE SET cache_key = excluded.cache_key, body_json = excluded.body_json, made_at = excluded.made_at`,
		materialsVariant(nf), key+"|"+erdMaterialsVersion, string(body), time.Now().UTC().Format(time.RFC3339))
	if err != nil {
		return fmt.Errorf("store erd materials: %w", err)
	}
	return nil
}
