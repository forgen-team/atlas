package egress

import (
	"context"
	"errors"
	"fmt"
	"github.com/forgen-team/atlas/internal/i18n"
	"sort"
	"strconv"
	"strings"

	"github.com/forgen-team/atlas/internal/evidence"
	"github.com/forgen-team/atlas/internal/llm"
	"github.com/forgen-team/atlas/internal/redact"
)

// Preview limits.
const (
	DefaultSample   = 40 // an L6 evidence pack holds up to 40 items (DESIGN §6.2)
	MaxPreviewItems = 1000
	sampleCount     = 3
	// contractTokens is the fixed system prompt (contract + schema) [추정].
	contractTokens = 600
)

// outputTokens is the expected output size per point [추정 — DESIGN §6.5].
var outputTokens = map[llm.Point]int{llm.L1: 200, llm.L2: 800, llm.L3: 800, llm.L4: 600, llm.L5: 600, llm.L6: 1500, llm.L7: 1200, llm.L8: 300, llm.L9: 1500, llm.L10: 1500, llm.L11: 100, llm.L12: 2000, llm.L13: 3000}

// ErrInvalid marks a bad preview request (unknown point, too many ids).
var ErrInvalid = errors.New("egress: invalid request")

// PreviewRequest names the evidence to send, or asks for a sample of the
// most recent live evidence when EvidenceIDs is empty.
type PreviewRequest struct {
	Point       llm.Point `json:"point"`
	EvidenceIDs []string  `json:"evidenceIds"`
	Sample      int       `json:"sample"`
}

// SourceShare is the part of the evidence from one kind of source.
type SourceShare struct {
	Kind  string  `json:"kind"`
	Count int     `json:"count"`
	Ratio float64 `json:"ratio"`
}

// Sample is one evidence item exactly as it would be sent (after masking).
type Sample struct {
	EvidenceID string `json:"evidenceId"`
	Kind       string `json:"kind"`
	Label      string `json:"label"`
	Text       string `json:"text"`
	Masked     int    `json:"masked"` // replacements made now, at send time
}

// Refused is an evidence item the do-not-send list or the size limit stops.
type Refused struct {
	EvidenceID string `json:"evidenceId"`
	Reason     string `json:"reason"`
}

// PreviewResult is what the user sees before agreeing (DESIGN §8.3).
type PreviewResult struct {
	Point           llm.Point      `json:"point"`
	Provider        string         `json:"provider"`
	Model           string         `json:"model"`
	Destination     string         `json:"destination"`
	Enabled         bool           `json:"enabled"`
	Evidence        int            `json:"evidence"`
	Refused         []Refused      `json:"refused"`
	Bytes           int            `json:"bytes"`
	EstInputTokens  int            `json:"estInputTokens"`
	EstOutputTokens int            `json:"estOutputTokens"`
	EstCostUSD      float64        `json:"estCostUsd"`
	Sources         []SourceShare  `json:"sources"`
	Samples         []Sample       `json:"samples"`
	Redactions      map[string]int `json:"redactions"`
	Consent         *Consent       `json:"consent"`
	ConsentValid    bool           `json:"consentValid"`
	// CostlyPoints: every point that is on and uses an Opus model, whatever
	// point this preview is for — agreeing covers them all.
	CostlyPoints []CostlyPoint `json:"costlyPoints"`
}

// Preview masks the evidence exactly like a real call would and summarises
// it. It sends nothing.
func Preview(ctx context.Context, db evidence.DB, req PreviewRequest) (PreviewResult, error) {
	if req.Point == "" {
		req.Point = llm.L6
	}
	if !knownPoint(req.Point) {
		return PreviewResult{}, fmt.Errorf("%w: unknown point %q", ErrInvalid, req.Point)
	}
	s, err := Load(ctx, db)
	if err != nil {
		return PreviewResult{}, err
	}
	items, err := previewItems(ctx, db, req)
	if err != nil {
		return PreviewResult{}, err
	}
	consent, err := LoadConsent(ctx, db)
	if err != nil {
		return PreviewResult{}, err
	}
	res := PreviewResult{Point: req.Point, Provider: s.Effective(), Model: s.Model(req.Point), Destination: Destination(s),
		Enabled: s.Enabled(req.Point), Refused: []Refused{}, Sources: []SourceShare{}, Samples: []Sample{},
		Redactions: map[string]int{}, Consent: consent, ConsentValid: consent.Valid(s), CostlyPoints: s.CostlyPoints()}
	summarise(&res, items, s.Denylist())
	res.EstInputTokens = contractTokens + estimateTokens(res.Bytes)
	res.EstOutputTokens = outputTokens[req.Point]
	res.EstCostUSD = llm.Config{}.EstimateCostUSD(res.Model, res.EstInputTokens, res.EstOutputTokens)
	return res, nil
}

func previewItems(ctx context.Context, db evidence.DB, req PreviewRequest) ([]evidence.Evidence, error) {
	if len(req.EvidenceIDs) > MaxPreviewItems {
		return nil, fmt.Errorf("%w: at most %d evidence ids", ErrInvalid, MaxPreviewItems)
	}
	if len(req.EvidenceIDs) == 0 {
		n := req.Sample
		if n <= 0 || n > MaxPreviewItems {
			n = DefaultSample
		}
		return evidence.Query(ctx, db, `rowid IN (SELECT rowid FROM evidence WHERE state = ? ORDER BY captured_at DESC LIMIT ?)`, evidence.StateLive, n)
	}
	out := make([]evidence.Evidence, 0, len(req.EvidenceIDs))
	for _, eid := range req.EvidenceIDs {
		ev, err := evidence.Get(ctx, db, eid)
		if err != nil {
			return nil, err
		}
		out = append(out, ev)
	}
	return out, nil
}

// summarise masks each item and fills counts, shares and samples. Samples
// prefer items where masking happened, so the user sees it working.
func summarise(res *PreviewResult, items []evidence.Evidence, deny redact.Denylist) {
	kinds := map[string]int{}
	var masked, plain []Sample
	for i, ev := range items {
		label := Label(ev)
		text := fmt.Sprintf("E%d [%s %s] \"%s\"", i+1, ev.Kind, label, ev.Quote)
		out, rep, err := redact.Outbound(text, deny)
		if err != nil {
			res.Refused = append(res.Refused, Refused{EvidenceID: ev.ID, Reason: refusalReason(err)})
			continue
		}
		res.Evidence++
		res.Bytes += len(out) + 1
		kinds[ev.Kind]++
		for k, n := range rep.Counts {
			res.Redactions[k] += n
		}
		sm := Sample{EvidenceID: ev.ID, Kind: ev.Kind, Label: label, Text: out, Masked: rep.Total}
		if rep.Markers > 0 {
			masked = append(masked, sm)
		} else {
			plain = append(plain, sm)
		}
	}
	res.Samples = append(res.Samples, firstN(append(masked, plain...), sampleCount)...)
	for k, n := range kinds {
		res.Sources = append(res.Sources, SourceShare{Kind: k, Count: n, Ratio: float64(n) / float64(res.Evidence)})
	}
	sort.Slice(res.Sources, func(i, j int) bool {
		if res.Sources[i].Count != res.Sources[j].Count {
			return res.Sources[i].Count > res.Sources[j].Count
		}
		return res.Sources[i].Kind < res.Sources[j].Kind
	})
}

func firstN(s []Sample, n int) []Sample {
	if len(s) > n {
		return s[:n]
	}
	return s
}

func refusalReason(err error) string {
	switch {
	case errors.Is(err, redact.ErrDenied):
		return i18n.T("srv.egress.refused.denied", strings.TrimPrefix(err.Error(), redact.ErrDenied.Error()+": "))
	case errors.Is(err, redact.ErrTooLarge):
		return i18n.T("srv.egress.refused.large")
	}
	return err.Error()
}

// estimateTokens: about 3 bytes per token for mixed Korean/code text [추정].
func estimateTokens(bytes int) int { return (bytes + 2) / 3 }

// Label is the evidence locator as one short line (DESIGN §6.3 pack format).
func Label(ev evidence.Evidence) string {
	l := ev.Locator
	switch {
	case l.Path != "":
		s := l.Path
		if l.Repo != "" {
			s = l.Repo + "/" + s
		}
		if l.StartLine > 0 {
			s += ":" + strconv.Itoa(l.StartLine) + "-" + strconv.Itoa(l.EndLine)
		}
		if len(l.Commit) >= 7 {
			s += " @" + l.Commit[:7]
		}
		return s
	case l.PRNumber > 0:
		return "pr #" + strconv.Itoa(l.PRNumber)
	case l.IssueKey != "":
		return l.IssueKey
	case l.Channel != "":
		return "#" + strings.TrimPrefix(l.Channel, "#")
	case l.DocID != "":
		if l.Heading != "" {
			return l.DocID + " › " + l.Heading
		}
		return l.DocID
	}
	return ev.ID
}
