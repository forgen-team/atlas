package flow

import (
	"os"
	"testing"

	"github.com/forgen-team/atlas/internal/i18n"
)

// TestMain runs the package's tests in Korean: they check the Korean screen
// words word for word. TestFlowEnglish checks the English default.
func TestMain(m *testing.M) {
	i18n.SetLang(i18n.Korean)
	os.Exit(m.Run())
}

func TestFlowEnglish(t *testing.T) {
	before := i18n.Current()
	i18n.SetLang(i18n.English)
	t.Cleanup(func() { i18n.SetLang(before) })
	v, err := Relation(ctx, erdFixture(t).db, "")
	if err != nil {
		t.Fatal(err)
	}
	if len(v.Lanes) != 2 || v.Lanes[1].Name != "No area" {
		t.Errorf("lanes %+v", v.Lanes)
	}
	if got := stageLabel(StageHandler); got != "Handler" {
		t.Errorf("stageLabel = %q", got)
	}
	if got := StageLabel(StageNameService); got != "Service" {
		t.Errorf("StageLabel = %q", got)
	}
	if got := StageLabel("x"); got != "x" {
		t.Errorf("StageLabel(unknown) = %q", got)
	}
}
