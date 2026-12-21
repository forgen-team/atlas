package llm

import (
	"fmt"
	"testing"

	"github.com/forgen-team/atlas/internal/i18n"
)

func TestFailMessage(t *testing.T) {
	prev := i18n.Current()
	t.Cleanup(func() { i18n.SetLang(prev) })
	i18n.SetLang(i18n.Korean)
	busy := fmt.Errorf("%w: gateway: HTTP 429: queue_full: gateway interactive queue is full", ErrBusy)
	if got, want := FailMessage(busy), i18n.T("srv.llm.fail.busy"); got != want {
		t.Fatalf("busy = %q, want %q", got, want)
	}
	if got := FailMessage(fmt.Errorf("%w: gateway: dial", ErrUnavailable)); got != i18n.T("srv.llm.fail.unavailable") {
		t.Fatalf("unavailable = %q", got)
	}
	if got := FailMessage(fmt.Errorf("gateway: HTTP 400: bad")); got != i18n.T("srv.llm.fail.other") {
		t.Fatalf("other = %q", got)
	}
}

func TestStoredFailLine(t *testing.T) {
	prev := i18n.Current()
	t.Cleanup(func() { i18n.SetLang(prev) })
	i18n.SetLang(i18n.Korean)
	busy := i18n.T("srv.llm.fail.busy")
	enBusy, _ := i18n.Lookup("srv.llm.fail.busy")
	for _, c := range []struct {
		stored      string
		unavailable bool
		want        string
	}{
		{"gateway: HTTP 429: queue_full: gateway interactive queue is full", false, busy},
		{"llm: provider busy: anthropic: HTTP 429: overloaded", false, busy},
		{enBusy.En, false, busy},
		{busy, false, busy},
		{"llm: provider unavailable: gateway: dial tcp", true, i18n.T("srv.llm.fail.unavailable")},
		{"gateway: HTTP 500: boom", false, i18n.T("srv.llm.fail.other")},
		{"context deadline exceeded", false, i18n.T("srv.llm.fail.other")},
		// A screen line of another step stays, even when it quotes an error.
		{"AI 응답을 해석하지 못했어요: llm: decode JSON: eof", false, "AI 응답을 해석하지 못했어요: llm: decode JSON: eof"},
		{"", false, ""},
	} {
		if got := StoredFailLine(c.stored, c.unavailable); got != c.want {
			t.Errorf("StoredFailLine(%q) = %q, want %q", c.stored, got, c.want)
		}
	}
}
