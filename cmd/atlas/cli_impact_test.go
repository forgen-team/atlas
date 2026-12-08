package main

import (
	"bytes"
	"errors"
	"reflect"
	"testing"

	"github.com/forgen-team/atlas/internal/config"
	"github.com/forgen-team/atlas/internal/impact"
)

func TestParseImpactArgs(t *testing.T) {
	cases := map[string]struct {
		args []string
		want impact.Input
	}{
		"symbols": {[]string{"--symbol", "be:src/a.ts#f", "--symbol", "src/b.ts", "--depth", "2"},
			impact.Input{Kind: "symbols", Targets: []string{"be:src/a.ts#f", "src/b.ts"}, Depth: 2}},
		"diff":         {[]string{"--diff", "be", "develop..feature/x", "--no-llm"}, impact.Input{Kind: "diff", Source: "be", Base: "develop", Head: "feature/x", NoLLM: true}},
		"triple dot":   {[]string{"--diff", "be", "a...b"}, impact.Input{Kind: "diff", Source: "be", Base: "a", Head: "b"}},
		"pr":           {[]string{"--pr", "be", "1501", "--predict", "결제, 결제"}, impact.Input{Kind: "pr", Source: "be", PR: 1501, Prediction: "결제, 결제"}},
		"pr no source": {[]string{"--pr", "7"}, impact.Input{Kind: "pr", PR: 7}},
	}
	for name, c := range cases {
		got, _, err := parseImpactArgs(c.args)
		if err != nil || !reflect.DeepEqual(got, c.want) {
			t.Errorf("%s: %+v, %v; want %+v", name, got, err, c.want)
		}
	}
	for _, bad := range [][]string{{"--diff", "be"}, {"--diff", "be", "nodots"}, {"--pr", "be"}, {"--depth", "x"}, {"--what"}} {
		if _, _, err := parseImpactArgs(bad); !errors.Is(err, errUsage) {
			t.Errorf("%v accepted", bad)
		}
	}
}

func TestImpactCLINeedsSnapshot(t *testing.T) {
	cfg := config.Config{DataDir: t.TempDir()}
	var out bytes.Buffer
	if err := runCLI(cfg, []string{"ws", "create", "acme"}, &out); err != nil {
		t.Fatal(err)
	}
	err := runCLI(cfg, []string{"impact", "acme", "--symbol", "src/a.ts#f", "--no-llm"}, &out)
	if err == nil || !bytes.Contains([]byte(err.Error()), []byte("snapshot")) {
		t.Fatalf("impact without snapshot: %v", err)
	}
}
