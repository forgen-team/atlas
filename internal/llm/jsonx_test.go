package llm

import (
	"errors"
	"testing"
)

func TestExtractJSON(t *testing.T) {
	cases := map[string]string{
		`{"a":1}`:                      `{"a":1}`,
		"```json\n{\"a\": [1,2]}\n```": `{"a": [1,2]}`,
		`Here you go: {"a":"x}y"} Hope it helps {`:   `{"a":"x}y"}`,
		"note {not json} then {\"ok\":true}":         `{"ok":true}`,
		`[{"a":1},{"a":2}]`:                          `[{"a":1},{"a":2}]`,
		"\xef\xbb\xbf{\"a\":\"say \\\"hi\\\" {x}\"}": `{"a":"say \"hi\" {x}"}`,
	}
	for in, want := range cases {
		got, err := ExtractJSON(in)
		if err != nil || string(got) != want {
			t.Errorf("%q: got %q err %v, want %q", in, got, err, want)
		}
	}
	for _, in := range []string{"", "no json here", `{"a":`, "{broken: true}"} {
		if _, err := ExtractJSON(in); !errors.Is(err, ErrNoJSON) {
			t.Errorf("%q: err %v", in, err)
		}
	}
}

func TestDecodeJSON(t *testing.T) {
	type out struct {
		HasDecision bool     `json:"hasDecision"`
		Topics      []string `json:"topics"`
	}
	v, err := DecodeJSON[out]("```\n{\"hasDecision\":true,\"topics\":[\"discount\"]}\n```")
	if err != nil || !v.HasDecision || len(v.Topics) != 1 {
		t.Fatalf("%+v %v", v, err)
	}
	if _, err := DecodeJSON[out](`{"hasDecision":"yes"}`); err == nil {
		t.Fatal("type mismatch accepted")
	}
}
