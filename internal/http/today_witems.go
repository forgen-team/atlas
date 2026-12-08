//go:build witems

package httpapi

import "context"

func init() { appSetupStep = (*todayAPI).witemsStep }

// witemsStep: once the Mac has sent any workspace data (a full copy or a
// collected source), first use is over — ① 맥 연결 and ② 저장소 고르기 are
// done whatever the inventory and plan say. Older collectors never report an
// inventory (POST /v1/collect/inventory) and run without a plan
// (--install-agent --workspace), and must not hide 오늘 behind the setup card.
// The inventory only fills the ② picker. On the Witems server a workspace
// file exists only once the Mac sent something (summary import or full
// copy), so a listed workspace counts even when reading it failed and it was
// skipped in states.
func (t *todayAPI) witemsStep(ctx context.Context, states []wsState) (*setupStepInfo, error) {
	for _, s := range states {
		if s.hasData() {
			return nil, nil
		}
	}
	if list, err := t.m.List(ctx); err == nil && len(list) > 0 {
		return nil, nil
	}
	reported, planned := true, 1
	if t.setup != nil {
		var err error
		if reported, planned, err = t.setup.SetupState(ctx); err != nil {
			return nil, err
		}
	}
	switch {
	case !reported:
		return &setupStepInfo{1, "맥 연결", "맥이 아직 연결되지 않았어요", "맥 연결 토큰 만들기", "/settings/collect"}, nil
	case planned == 0:
		return &setupStepInfo{2, "저장소 고르기", "모을 저장소를 골라 주세요", "저장소 고르기", "/settings/collect?new=1"}, nil
	}
	return &setupStepInfo{3, "첫 수집", "맥이 다음에 깨어날 때 모아요(최대 1시간)", "지금 모으기", "/settings/collect"}, nil
}
