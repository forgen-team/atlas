package jira

import (
	"encoding/json"
	"strings"
	"testing"
)

const adfSample = `{"type":"doc","version":1,"content":[
 {"type":"heading","attrs":{"level":2},"content":[{"type":"text","text":"결제 상한"}]},
 {"type":"paragraph","content":[
   {"type":"text","text":"할인은 "},
   {"type":"text","text":"50000","marks":[{"type":"code"}]},
   {"type":"text","text":"원. 참고 "},
   {"type":"text","text":"문서","marks":[{"type":"link","attrs":{"href":"https://x.example/doc"}}]},
   {"type":"hardBreak"},
   {"type":"mention","attrs":{"id":"u1","text":"@홍길동"}}]},
 {"type":"bulletList","content":[
   {"type":"listItem","content":[{"type":"paragraph","content":[{"type":"text","text":"하나"}]}]},
   {"type":"listItem","content":[{"type":"paragraph","content":[{"type":"text","text":"둘"}]},
     {"type":"bulletList","content":[{"type":"listItem","content":[{"type":"paragraph","content":[{"type":"text","text":"둘-1"}]}]}]}]}]},
 {"type":"orderedList","content":[
   {"type":"listItem","content":[{"type":"paragraph","content":[{"type":"text","text":"먼저"}]}]},
   {"type":"listItem","content":[{"type":"paragraph","content":[{"type":"text","text":"다음"}]}]}]},
 {"type":"codeBlock","attrs":{"language":"ts"},"content":[{"type":"text","text":"if (age < 6) rate = 0.7;"}]},
 {"type":"blockquote","content":[{"type":"paragraph","content":[{"type":"text","text":"인용"}]}]},
 {"type":"table","content":[
   {"type":"tableRow","content":[
     {"type":"tableHeader","content":[{"type":"paragraph","content":[{"type":"text","text":"나이"}]}]},
     {"type":"tableHeader","content":[{"type":"paragraph","content":[{"type":"text","text":"율"}]}]}]},
   {"type":"tableRow","content":[
     {"type":"tableCell","content":[{"type":"paragraph","content":[{"type":"text","text":"6세 미만"}]}]},
     {"type":"tableCell","content":[{"type":"paragraph","content":[{"type":"text","text":"70%"}]}]}]}]}
]}`

func TestADFToText(t *testing.T) {
	got := ADFToText(json.RawMessage(adfSample))
	want := []string{
		"## 결제 상한",
		"할인은 `50000`원. 참고 문서 (https://x.example/doc)\n@홍길동",
		"- 하나\n- 둘\n  - 둘-1",
		"1. 먼저\n2. 다음",
		"```ts\nif (age < 6) rate = 0.7;\n```",
		"> 인용",
		"| 나이 | 율 |\n| --- | --- |\n| 6세 미만 | 70% |",
	}
	for _, w := range want {
		if !strings.Contains(got, w) {
			t.Errorf("missing %q in:\n%s", w, got)
		}
	}
}

func TestADFEdgeCases(t *testing.T) {
	for in, want := range map[string]string{
		`null`:                        "",
		``:                            "",
		`"plain text"`:                "plain text",
		`{"type":"doc","content":[]}`: "",
		`not json`:                    "",
	} {
		if got := ADFToText(json.RawMessage(in)); got != want {
			t.Errorf("ADFToText(%q) = %q, want %q", in, got, want)
		}
	}
}
