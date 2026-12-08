package evidence

import (
	"reflect"
	"testing"
)

func TestSpanHashNormalizes(t *testing.T) {
	a := "export const LIMIT = 30 // minutes\nconst msg = 'hi'\n"
	b := "export   const LIMIT=30\n/* block\ncomment */ const msg = \"hi\"\n"
	if SpanHash(a, 1, 2) != SpanHash(b, 1, 3) {
		t.Error("whitespace, comments and quote style must not change the span hash")
	}
	if SpanHash(a, 1, 1) == SpanHash("export const LIMIT = 60\n", 1, 1) {
		t.Error("a value change must change the span hash")
	}
	// Lines are taken from the whole-file lexing: line 2 starts inside the comment.
	c := "/* start\n end */ const x = 1\n"
	if SpanHash(c, 2, 2) != SpanHash("const x = 1\n", 1, 1) {
		t.Error("a span starting inside a block comment must skip the comment")
	}
}

func TestTokenize(t *testing.T) {
	toks := Tokenize("const a_b = 30_000; // c\nlet s = `x\ny`\nf(1.5)")
	var got []string
	for _, tk := range toks {
		got = append(got, tk.Kind+":"+tk.Text)
	}
	want := []string{"id:const", "id:a_b", "p:=", "num:30000", "p:;", "id:let", "id:s", "p:=", "str:x\ny", "id:f", "p:(", "num:1.5", "p:)"}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("tokens\n got %v\nwant %v", got, want)
	}
	if toks[len(toks)-1].Line != 4 {
		t.Errorf("line of last token = %d, want 4", toks[len(toks)-1].Line)
	}
}

func TestSimilarity(t *testing.T) {
	fn := "function calcDiscount(amount) {\n  const rate = 0.3\n  return Math.min(amount * rate, 50000)\n}\n"
	renamed := "function computeDiscount(amount) {\n  const rate = 0.3\n  return Math.min(amount * rate, 50000)\n}\n"
	other := "export const routes = [\n  { path: '/a', name: 'a' },\n]\n"
	if s := Similarity(Tokenize(fn), Tokenize(renamed)); s < 0.8 {
		t.Errorf("rename similarity %.2f < 0.8", s)
	}
	if s := Similarity(Tokenize(fn), Tokenize(other)); s >= 0.8 {
		t.Errorf("unrelated similarity %.2f ≥ 0.8", s)
	}
	if !SameLiterals(Tokenize(fn), Tokenize(renamed)) {
		t.Error("a rename keeps the literals")
	}
	if SameLiterals(Tokenize(fn), Tokenize("function calcDiscount(amount) {\n  const rate = 0.2\n  return Math.min(amount * rate, 50000)\n}\n")) {
		t.Error("a value change must change the literals")
	}
}

func norms(lits []Literal) []string {
	var out []string
	for _, l := range lits {
		out = append(out, l.Kind+":"+l.Norm)
	}
	return out
}

func TestExtractLiterals(t *testing.T) {
	cases := []struct {
		claim string
		want  []string
	}{
		{"할인 상한은 5만 원이다.", []string{"number:50000"}},
		{"하루 1,000건, 61%, 1.5억", []string{"number:1000", "number:61", "number:150000000"}},
		{"30만큼 늘린다", []string{"number:30"}},
		{"v2 와 calc2 는 숫자가 아니다", nil},
		{"`calcDiscount` 는 SESSION_TIMEOUT_MIN 과 max_retry, getUserName 을 쓴다 (PAY-123)",
			[]string{"identifier:calcDiscount", "identifier:PAY-123", "identifier:SESSION_TIMEOUT_MIN", "identifier:max_retry", "identifier:getUserName"}},
		{`오류 문구는 "결제 실패" 이고 ‘재시도 3회’ 라고 쓴다`, []string{"string:결제 실패", "string:재시도 3회"}},
		{"`amount * 0.3` 을 돌려준다", []string{"code:amount * 0.3"}},
	}
	for _, c := range cases {
		if got := norms(ExtractLiterals(c.claim)); !reflect.DeepEqual(got, c.want) {
			t.Errorf("%q\n got %v\nwant %v", c.claim, got, c.want)
		}
	}
	if u := ExtractLiterals("30분 뒤 만료")[0].Unit; u != "분" {
		t.Errorf("unit = %q, want 분", u)
	}
}

func TestVerify(t *testing.T) {
	code := "export const DISCOUNT_LIMIT = 50_000\nfunction computeDiscount(a) { throw new Error('결제 실패') }"
	cases := []struct {
		name, claim string
		ok          bool
		missing     []string
	}{
		{"맞는 숫자", "할인 상한은 5만 원이다.", true, nil},
		{"틀린 숫자", "할인 상한은 6만 원이다.", false, []string{"6만 원"}},
		{"없는 식별자", "`calcDiscount` 가 상한 50000 을 적용한다.", false, []string{"`calcDiscount`"}},
		{"식별자 접두어는 불일치", "DISCOUNT 는 DISCOUNT_LIM 으로 정한다.", false, []string{"DISCOUNT_LIM"}},
		{"따옴표 문자열", `실패하면 "결제 실패" 를 보여 준다.`, true, nil},
		{"없는 따옴표 문자열", `실패하면 "결제 오류" 를 보여 준다.`, false, []string{`"결제 오류"`}},
		{"리터럴 없음은 통과 아님", "상한을 넘으면 오류를 낸다.", false, nil},
	}
	for _, c := range cases {
		v := Verify(c.claim, code)
		if v.OK != c.ok || !reflect.DeepEqual(v.Missing, append([]string{}, c.missing...)) {
			t.Errorf("%s: ok=%v missing=%v, want ok=%v missing=%v", c.name, v.OK, v.Missing, c.ok, c.missing)
		}
	}
	if v := Verify("만료는 30분이다", "SESSION_TIMEOUT_MIN = 60"); !reflect.DeepEqual(v.OtherNumbers, []string{"60"}) {
		t.Errorf("other numbers = %v, want [60]", v.OtherNumbers)
	}
}

func checked(kind, claim, quote string) Checked {
	return Checked{Kind: kind, State: StateLive, Verify: Verify(claim, quote), Quote: quote}
}

func TestGradeByEvidenceKind(t *testing.T) {
	claim := "할인 상한은 5만 원이다."
	code := checked(KindCodeSpan, claim, "const LIMIT = 50000")
	doc := checked(KindDocSection, claim, "상한은 5만 원입니다.")
	codeMiss := checked(KindCodeSpan, claim, "const LIMIT = limit()")
	human := checked(KindHuman, claim, "김 팀장: 상한 5만 원")
	metric := checked(KindMetric, claim, "최근 90일 50000건")
	gone := code
	gone.State = StateOrphaned
	cases := []struct {
		name  string
		items []Checked
		want  string
	}{
		{"근거 없음", nil, GradeUnknown},
		{"사라진 근거만", []Checked{gone}, GradeUnknown},
		{"사람 근거", []Checked{human}, GradeInferred},
		{"지표 근거", []Checked{metric}, GradeInferred},
		{"코드 대조 실패", []Checked{codeMiss}, GradeInferred},
		{"문서 일치", []Checked{doc}, GradeDoc},
		{"코드 실패 + 문서 일치", []Checked{codeMiss, doc}, GradeDoc},
		{"코드 일치", []Checked{code}, GradeCode},
		{"코드 + 문서 + 사람", []Checked{human, doc, code}, GradeCode},
	}
	for _, c := range cases {
		if g, _ := GradeClaim(c.items); g != c.want {
			t.Errorf("%s: grade %s, want %s", c.name, g, c.want)
		}
	}
	// Monotonic: adding evidence of a stronger kind never lowers the grade.
	ladder := [][]Checked{nil, {human}, {human, doc}, {human, doc, code}}
	prev := -1
	for i, items := range ladder {
		g, _ := GradeClaim(items)
		if GradeRank(g) < prev {
			t.Errorf("step %d: grade %s went down", i, g)
		}
		prev = GradeRank(g)
	}
	// A claim without literals cannot be machine-checked: inferred at best.
	if g, _ := GradeClaim([]Checked{checked(KindCodeSpan, "상한을 넘으면 막는다.", "if (a > LIMIT) throw x")}); g != GradeInferred {
		t.Errorf("no literals: %s, want inferred", g)
	}
	// The union of code quotes counts: each literal in some code span.
	split := "`calcDiscount` 는 상한 5만 원을 쓴다."
	if g, _ := GradeClaim([]Checked{checked(KindCodeSpan, split, "function calcDiscount(a) {"), checked(KindCodeSpan, split, "LIMIT = 50000")}); g != GradeCode {
		t.Errorf("union of code quotes: %s, want code", g)
	}
	if MinGrade(GradeCode, GradeInferred, GradeDoc) != GradeInferred || MinGrade() != GradeUnknown {
		t.Error("MinGrade")
	}
}

func TestConflictDocVsCode(t *testing.T) {
	claim := "세션은 30분 후 만료된다."
	doc := checked(KindDocSection, claim, "로그인 세션은 30분 후 만료됩니다.")
	code := checked(KindCodeSpan, claim, "export const SESSION_TIMEOUT_MIN = 60")
	g, conflict := GradeClaim([]Checked{doc, code})
	if !conflict || g != GradeInferred {
		t.Errorf("doc 30분 vs code 60: grade %s conflict %v, want inferred + conflict", g, conflict)
	}
	// With an identifier: the code span names the same constant, so it is about the same thing.
	named := "세션 만료(`SESSION_TIMEOUT_MIN`)는 30분이다."
	if _, conflict := GradeClaim([]Checked{checked(KindDocSection, named, "세션은 30분 후 만료"), checked(KindCodeSpan, named, "SESSION_TIMEOUT_MIN = 60")}); !conflict {
		t.Error("named constant 60 vs doc 30: want conflict")
	}
	// A code span about something else (none of the claim's names) is not a conflict.
	if _, conflict := GradeClaim([]Checked{checked(KindDocSection, named, "SESSION_TIMEOUT_MIN 은 30분"), checked(KindCodeSpan, named, "RETRY = 3")}); conflict {
		t.Error("unrelated code span must not conflict")
	}
	// Agreeing evidence: no conflict, code grade.
	if g, conflict := GradeClaim([]Checked{doc, checked(KindCodeSpan, claim, "SESSION_TIMEOUT_MIN = 30")}); conflict || g != GradeCode {
		t.Errorf("agreeing: grade %s conflict %v", g, conflict)
	}
}

func TestLines(t *testing.T) {
	if s, ok := Lines("a\nb\nc\n", 2, 3); !ok || s != "b\nc" {
		t.Errorf("Lines = %q %v", s, ok)
	}
	if _, ok := Lines("a\nb\n", 2, 3); ok {
		t.Error("range past the end must fail")
	}
}
