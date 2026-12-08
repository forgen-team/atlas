package impact

import (
	"errors"
	"strings"
	"testing"

	"github.com/forgen-team/atlas/internal/i18n"
)

// A copy extracted by an older extractor version (Witems copies uploaded by
// an older collector cannot be re-extracted) still answers, for one target
// and for several targets of one repository.
func TestOldExtractorVersionStillAnalyzes(t *testing.T) {
	db := fixture(t, "")
	run(t, db, `UPDATE extract_runs SET version = '3'`)
	for _, targets := range [][]string{
		{"shop-backend:src/pay/service.ts"},
		{"shop-backend:src/pay/service.ts", "shop-backend:src/pay/repo.ts", "shop-backend:src/pay/routes.ts"},
	} {
		g, err := Analyze(ctx, db, Input{Kind: KindSymbols, Targets: targets})
		if err != nil {
			t.Fatalf("%v: %v", targets, err)
		}
		if len(g.Seeds) != len(targets) {
			t.Fatalf("%v: seeds = %+v", targets, g.Seeds)
		}
		for _, s := range g.Seeds {
			if s.Source != "shop-backend" {
				t.Errorf("%v: seed %s from %s", targets, s.Path, s.Source)
			}
		}
		if len(g.Nodes) == 0 {
			t.Errorf("%v: nothing reached", targets)
		}
	}
}

// With nothing extracted at all the run fails with NO_EXTRACT and a plain
// Korean line, not the internal error text.
func TestNoExtractRunHasCodeAndPlainMessage(t *testing.T) {
	db := fixture(t, "")
	run(t, db, `DELETE FROM extract_runs`)
	if _, err := Analyze(ctx, db, Input{Kind: KindSymbols, Targets: []string{"src/pay/service.ts"}}); !errors.Is(err, ErrNoSnapshot) {
		t.Fatalf("err = %v, want ErrNoSnapshot", err)
	}
	r, err := Create(ctx, db, wsID, Input{Kind: KindSymbols, Targets: []string{"src/pay/service.ts"}, NoLLM: true})
	if err != nil {
		t.Fatal(err)
	}
	r, err = Execute(ctx, db, nil, r.ID)
	if err != nil {
		t.Fatal(err)
	}
	if r.State != StateFailed || r.ErrorCode != CodeNoExtract || r.ErrorMessage != i18n.T("srv.impact.no_extract") {
		t.Fatalf("run = state %s code %q message %q", r.State, r.ErrorCode, r.ErrorMessage)
	}
	if md := Markdown(r); !strings.Contains(md, "- 오류: "+i18n.T("srv.impact.no_extract")) || strings.Contains(md, "sync and extract") {
		t.Errorf("markdown = %s", md)
	}
	list, err := List(ctx, db, 10)
	if err != nil || len(list) != 1 || list[0].ErrorCode != CodeNoExtract {
		t.Fatalf("list = %+v, %v", list, err)
	}
}

func TestDescribeError(t *testing.T) {
	for _, c := range []struct{ raw, code, msg string }{
		{"", "", ""},
		{ErrNoSnapshot.Error(), CodeNoExtract, i18n.T("srv.impact.no_extract")},
		{badInput("PR 번호가 필요해요").Error(), CodeBadInput, "PR 번호가 필요해요"},
		{"get impact run: database is locked", CodeFailed, i18n.T("srv.impact.failed")},
	} {
		if code, msg := DescribeError(c.raw); code != c.code || msg != c.msg {
			t.Errorf("DescribeError(%q) = %q %q, want %q %q", c.raw, code, msg, c.code, c.msg)
		}
	}
}
