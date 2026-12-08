package graph

import (
	"cmp"
	"slices"
)

// 핵심 흐름 규칙 줄(QA-01): AI 초안 없이(공급자 none) 영역을 확정해도 띠가 비어
// 처음 둘러보기가 "핵심 흐름이 아직 없어요" 로 영역 정하기에 되돌려 보내던 막힘을 푼다.
// 사람이 정한 핵심 흐름 줄(SetFlow·band core)도, 핵심 흐름을 제안한 초안도 없을 때만
// 확정한 영역으로 읽기용 줄을 세운다 — 저장하지 않는다(areas 표는 사람이 정할 때만 바뀐다).
// 순서는 코드에서 찾은 영역 사이 호출·같은 표: 부르는 쪽(화면)이 먼저, 불리는 쪽(서버)이 뒤.

// RuleCoreFlow puts the confirmed areas with no band (and components) on
// the core flow line of this read, callers before callees, at most
// maxCoreAreas; true when it did. It leaves the board alone when an area is
// already core. The board is re-sorted like AreaBoard.
func RuleCoreFlow(b *Board) bool {
	var picked []int
	for i, a := range b.Areas {
		if a.Band == BandCore {
			return false
		}
		if a.Confirmed && a.Band == BandNone && a.Components > 0 {
			picked = append(picked, i)
		}
	}
	if len(picked) == 0 {
		return false
	}
	net := map[string]int{} // weight out − weight in, per area
	for _, r := range b.Relations {
		w := r.Calls + r.Tables
		net[r.From] += w
		net[r.To] -= w
	}
	slices.SortStableFunc(picked, func(x, y int) int {
		ax, ay := b.Areas[x], b.Areas[y]
		return cmp.Or(cmp.Compare(net[ay.ID], net[ax.ID]), cmp.Compare(ay.Components, ax.Components), cmp.Compare(ax.Name, ay.Name))
	})
	for n, i := range picked[:min(len(picked), maxCoreAreas)] {
		b.Areas[i].Band, b.Areas[i].Order = BandCore, n+1
	}
	slices.SortStableFunc(b.Areas, boardOrder)
	return true
}
