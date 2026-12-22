package narrate

import (
	"context"
	"database/sql"
	"fmt"

	"github.com/forgen-team/atlas/internal/egress"
	"github.com/forgen-team/atlas/internal/llm"
	"github.com/forgen-team/atlas/internal/outlang"
	"github.com/forgen-team/atlas/internal/verify"
)

// The estimate is egress.Preview's formula (internal/egress/preview.go),
// applied to the exact prompts a run would send: a fixed contract of 600
// tokens, about 3 bytes per token, a fixed output size per point and the
// price table of llm. TestPreviewMatchesEgress pins the two together.
const contractTokens = 600

// outputTokens per call [추정 — DESIGN §6.5], as egress.Preview.
var outputTokens = map[llm.Point]int{llm.L1: 200, llm.L2: 800, llm.L3: 800, llm.L4: 600, llm.L5: 600, llm.L6: 1500, llm.L7: 1200, llm.L8: 300, llm.L9: 1500, llm.L10: 1500, llm.L11: 100, llm.L12: 2000, llm.L13: 3000}

func estTokens(bytes int) int { return (bytes + 2) / 3 }

// PreviewPoint is the estimate for one point [추정].
type PreviewPoint struct {
	Point           llm.Point `json:"point"`
	Label           string    `json:"label"`
	Model           string    `json:"model"`
	Enabled         bool      `json:"enabled"`
	Targets         int       `json:"targets"` // every target of the point
	Pending         int       `json:"pending"` // what this run would send (limit applied, unchanged ones skipped)
	Calls           int       `json:"calls"`
	Bytes           int       `json:"bytes"`
	EstInputTokens  int       `json:"estInputTokens"`
	EstOutputTokens int       `json:"estOutputTokens"`
	EstCostUSD      float64   `json:"estCostUsd"`
}

// PreviewResult is what a run would send, before anything is sent.
type PreviewResult struct {
	Provider        string         `json:"provider"`
	Destination     string         `json:"destination"`
	ConsentValid    bool           `json:"consentValid"`
	Points          []PreviewPoint `json:"points"`
	Calls           int            `json:"calls"`
	EstInputTokens  int            `json:"estInputTokens"`
	EstOutputTokens int            `json:"estOutputTokens"`
	EstCostUSD      float64        `json:"estCostUsd"`
}

// Preview estimates a run of opt without sending anything or writing.
func Preview(ctx context.Context, db *sql.DB, opt Options) (PreviewResult, error) {
	points, err := ParsePoints(pointNames(opt.Points))
	if err != nil {
		return PreviewResult{}, err
	}
	s, err := egress.Load(ctx, db)
	if err != nil {
		return PreviewResult{}, err
	}
	consent, err := egress.LoadConsent(ctx, db)
	if err != nil {
		return PreviewResult{}, err
	}
	lang, err := outlang.Load(ctx, db)
	if err != nil {
		return PreviewResult{}, err
	}
	res := PreviewResult{Provider: s.Effective(), Destination: egress.Destination(s), ConsentValid: consent.Valid(s), Points: []PreviewPoint{}}
	for _, p := range points {
		pp, err := previewPoint(ctx, db, specs[p], s, lang, opt.Limit)
		if err != nil {
			return res, fmt.Errorf("preview %s: %w", p, err)
		}
		res.Points = append(res.Points, pp)
		res.Calls += pp.Calls
		res.EstInputTokens += pp.EstInputTokens
		res.EstOutputTokens += pp.EstOutputTokens
		res.EstCostUSD += pp.EstCostUSD
	}
	return res, nil
}

func previewPoint(ctx context.Context, db *sql.DB, sp *spec, s egress.Settings, lang outlang.Lang, limit int) (PreviewPoint, error) {
	model := s.Model(sp.point)
	pp := PreviewPoint{Point: sp.point, Label: egress.PointLabel(sp.point), Model: model, Enabled: s.Enabled(sp.point)}
	if err := db.QueryRowContext(ctx, sp.count).Scan(&pp.Targets); err != nil {
		return pp, fmt.Errorf("count targets: %w", err)
	}
	units, err := sp.load(ctx, db, limit)
	if err != nil {
		return pp, err
	}
	var pending []*unit
	for _, u := range units {
		prev, err := loadStored(ctx, db, sp.point, u.target)
		if err != nil {
			return pp, err
		}
		if prev == nil || prev.State != stateDone || prev.Hash != inputHash(sp, model, lang, u) {
			pending = append(pending, u)
		}
	}
	pp.Pending = len(pending)
	for i := 0; i < len(pending); i += sp.bundle {
		chunk := pending[i:min(i+sp.bundle, len(pending))]
		bytes := len(prompt(chunk, &verify.Pack{}))
		in, out := contractTokens+estTokens(bytes), outputTokens[sp.point]
		pp.Calls++
		pp.Bytes += bytes
		pp.EstInputTokens += in
		pp.EstOutputTokens += out
		pp.EstCostUSD += llm.Config{}.EstimateCostUSD(model, in, out)
	}
	return pp, nil
}
