package confluence

import (
	"strings"
	"testing"
)

const storageSample = `<h1>정산 정책</h1>
<p>할인 <strong>상한</strong>은&nbsp;<code>50000</code>원입니다. <a href="https://x.example/r">규정</a> 참고.<br/>둘째 줄</p>
<ac:structured-macro ac:name="toc" ac:schema-version="1"><ac:parameter ac:name="maxLevel">3</ac:parameter></ac:structured-macro>
<h2>세부</h2>
<ul><li>하나</li><li>둘<ul><li>둘-1</li></ul></li></ul>
<ol><li>먼저</li><li>다음</li></ol>
<ac:structured-macro ac:name="code" ac:schema-version="1"><ac:parameter ac:name="language">ts</ac:parameter><ac:plain-text-body><![CDATA[if (age < 6 && x > 1) {
  rate = 0.7;
}]]></ac:plain-text-body></ac:structured-macro>
<ac:structured-macro ac:name="info"><ac:rich-text-body><p>주의: 개정 예정</p></ac:rich-text-body></ac:structured-macro>
<table><tbody><tr><th>나이</th><th>율</th></tr><tr><td>6세 미만</td><td>70%</td></tr></tbody></table>
<p>관련: <ac:link><ri:page ri:content-title="환불 정책"/></ac:link> 그리고 <ac:structured-macro ac:name="status"><ac:parameter ac:name="title">완료</ac:parameter></ac:structured-macro>끝</p>
<ac:task-list><ac:task><ac:task-id>1</ac:task-id><ac:task-status>complete</ac:task-status><ac:task-body>확인함</ac:task-body></ac:task></ac:task-list>`

func TestStorageToMarkdown(t *testing.T) {
	got, err := StorageToMarkdown(storageSample)
	if err != nil {
		t.Fatal(err)
	}
	want := []string{
		"# 정산 정책",
		"할인 **상한**은 `50000`원입니다. [규정](https://x.example/r) 참고.\n둘째 줄",
		"## 세부",
		"- 하나\n- 둘\n  - 둘-1",
		"1. 먼저\n2. 다음",
		"```ts\nif (age < 6 && x > 1) {\n  rate = 0.7;\n}\n```",
		"주의: 개정 예정",
		"| 나이 | 율 |\n| --- | --- |\n| 6세 미만 | 70% |",
		"관련: 환불 정책 그리고 끝",
		"- [x] 확인함",
	}
	for _, w := range want {
		if !strings.Contains(got, w) {
			t.Errorf("missing %q in:\n%s", w, got)
		}
	}
	for _, gone := range []string{"toc", "maxLevel", "ac:", "<p>"} {
		if strings.Contains(got, gone) {
			t.Errorf("%q should be gone from:\n%s", gone, got)
		}
	}
}

func TestStorageEmptyAndBroken(t *testing.T) {
	if got, err := StorageToMarkdown(""); err != nil || got != "" {
		t.Fatalf("empty = %q, %v", got, err)
	}
	if got, err := StorageToMarkdown("<p>닫히지 않은 <b>태그"); err != nil || !strings.Contains(got, "닫히지 않은") {
		t.Fatalf("unclosed = %q, %v", got, err)
	}
}
