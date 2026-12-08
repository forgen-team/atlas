package impact

import "testing"

func TestLabelWithNamesPickedSeeds(t *testing.T) {
	in := Input{Kind: KindSymbols, SymbolIDs: []int64{7}}
	seeds := []Node{{SymbolID: 7, FileID: 3, Source: "api", Path: "src/user/password.dto.ts", Symbol: "src/user/password.dto.ts#UserPasswordDto"}}
	if got, want := in.labelWith(seeds), "api:src/user/password.dto.ts#UserPasswordDto"; got != want {
		t.Fatalf("label = %q, want %q", got, want)
	}
	in = Input{Kind: KindSymbols, Targets: []string{"src/a.ts"}, FileIDs: []int64{1, 2, 3}}
	seeds = []Node{{FileID: 1, Source: "api", Path: "x.ts"}, {FileID: 2, Source: "api", Path: "y.ts"}, {FileID: 3, Source: "api", Path: "z.ts"}}
	if got := in.labelWith(seeds); got != "src/a.ts, api:x.ts, api:y.ts, 1 selected" && got != "src/a.ts, api:x.ts, api:y.ts, 선택 1개" {
		t.Fatalf("label = %q", got)
	}
	if got := in.labelWith(nil); got != "src/a.ts, 3 selected" && got != "src/a.ts, 선택 3개" {
		t.Fatalf("label without seeds = %q", got)
	}
}
