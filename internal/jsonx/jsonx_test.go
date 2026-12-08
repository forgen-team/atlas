package jsonx

import (
	"encoding/json"
	"testing"
	"time"
)

type item struct {
	Path string   `json:"path"`
	Tags []string `json:"tags"`
}

type graph struct {
	Nodes   []item          `json:"nodes"`
	Coupled []item          `json:"coupled"`
	Hidden  []item          `json:"hidden,omitempty"`
	Opt     *item           `json:"opt"`
	Meta    map[string]any  `json:"meta"`
	Raw     json.RawMessage `json:"raw"`
	At      time.Time       `json:"at"`
	Bytes   []byte          `json:"bytes"`
	secret  []string
}

func encode(t *testing.T, v any) string {
	t.Helper()
	b, err := json.Marshal(EmptySlices(v))
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func TestEmptySlices(t *testing.T) {
	at := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	g := &graph{Nodes: []item{{Path: "a"}}, At: at, Meta: map[string]any{"list": []int(nil), "n": 1}}
	got := encode(t, map[string]any{"graph": g, "none": []string(nil)})
	want := `{"graph":{"nodes":[{"path":"a","tags":[]}],"coupled":[],"opt":null,"meta":{"list":[],"n":1},"raw":null,"at":"2026-01-02T03:04:05Z","bytes":null},"none":[]}`
	if got != want {
		t.Fatalf("\n got %s\nwant %s", got, want)
	}
	// the caller's value is untouched
	if g.Coupled != nil || g.Nodes[0].Tags != nil || g.Meta["list"].([]int) != nil {
		t.Fatal("EmptySlices modified its input")
	}
}

func TestEmptySlicesUnchangedReturnsSame(t *testing.T) {
	v := map[string]int{"a": 1}
	if got := EmptySlices(v); got == nil {
		t.Fatal("nil")
	}
	if EmptySlices(nil) != nil {
		t.Fatal("nil in, nil out")
	}
	if got := encode(t, []string(nil)); got != "[]" {
		t.Fatalf("top-level nil slice: %s", got)
	}
}
