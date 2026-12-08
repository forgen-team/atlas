package httpapi

import (
	"cmp"
	"context"
	"database/sql"
	"slices"

	"github.com/forgen-team/atlas/internal/flow"
	"github.com/forgen-team/atlas/internal/graph"
	"github.com/forgen-team/atlas/internal/narrate"
)

// 제품 지도 1단계(재설계 atlas.md §8-3·§8-7, GET /map?level=product): 영역 정하기와 같은
// 영역·관계 값(graph.AreaBoard)에 저장된 AI 초안과 영역마다 핵심 여정 3개를 붙인다.
// 처음 둘러보기(§10)도 이 값을 읽는다 — 둘러보기 진도는 저장하지 않는다(결정 20).
// 사람이 정한 핵심 흐름 줄도, 핵심 흐름을 제안한 초안도 없으면(AI 끔) 확정한 영역으로
// 규칙 줄을 세워 둘러보기를 연다(graph.RuleCoreFlow, QA-01) — 저장하지 않고 FlowRule 로 알린다.

// productJourneyMax: journeys shown per area (핵심 여정 ≤ 3).
const productJourneyMax = 3

type productMapView struct {
	graph.Board
	Journeys map[string]productJourneys `json:"journeys"` // area id → its journeys
	Draft    *narrate.AreaDraft         `json:"draft"`
	// FlowRule: the core band of this read is the rule line (not stored, nobody set it).
	FlowRule bool `json:"flowRule,omitempty"`
}

type productJourneys struct {
	Total     int                      `json:"total"`
	Generated int                      `json:"generated"` // journeys with a narration
	Top       []narrate.JourneySummary `json:"top"`       // narrated first, then named, at most productJourneyMax
}

func productMap(ctx context.Context, db *sql.DB) (productMapView, error) {
	b, err := graph.AreaBoard(ctx, db)
	if err != nil {
		return productMapView{}, err
	}
	d, err := narrate.LoadAreaDraft(ctx, db)
	if err != nil {
		return productMapView{}, err
	}
	list, err := narrate.ListJourneys(ctx, db, flow.JourneyFilter{})
	if err != nil {
		return productMapView{}, err
	}
	v := productMapView{Board: b, Draft: d, Journeys: journeysByArea(list)}
	if !draftProposesCore(d) {
		v.FlowRule = graph.RuleCoreFlow(&v.Board)
	}
	return v, nil
}

// draftProposesCore: the draft has a core flow line (shown on unconfirmed areas).
func draftProposesCore(d *narrate.AreaDraft) bool {
	return d != nil && slices.ContainsFunc(d.Areas, func(e narrate.AreaDraftEntry) bool { return e.Band == graph.BandCore })
}

func journeysByArea(list []narrate.JourneySummary) map[string]productJourneys {
	byArea := map[string][]narrate.JourneySummary{}
	for _, j := range list {
		if j.Area != nil {
			byArea[j.Area.ID] = append(byArea[j.Area.ID], j)
		}
	}
	out := make(map[string]productJourneys, len(byArea))
	for id, js := range byArea {
		rank := func(j narrate.JourneySummary) int {
			switch {
			case j.StepCount != nil:
				return 0
			case j.Named:
				return 1
			}
			return 2
		}
		slices.SortStableFunc(js, func(a, b narrate.JourneySummary) int { return cmp.Compare(rank(a), rank(b)) })
		p := productJourneys{Total: len(js), Top: js[:min(len(js), productJourneyMax)]}
		for _, j := range js {
			if j.StepCount != nil {
				p.Generated++
			}
		}
		out[id] = p
	}
	return out
}
