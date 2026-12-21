package ask

import "testing"

func TestChangedNumber(t *testing.T) {
	for q, want := range map[string]string{
		"비밀번호 최소 길이를 지금 8자에서 12자로 올리면": "8",
		"보관 기간을 30일 → 60일로 늘리면":        "30",
		"세션 만료를 5분에서 5분으로":             "",
		"3번 화면에서 저장하면":                 "",
		"주문을 취소하면 어디가 바뀌어?":            "",
	} {
		if got := changedNumber(q); got != want {
			t.Errorf("%s: %q, want %q", q, got, want)
		}
	}
}

// The number counts beside the thing's word and one other of the question's
// (password and min), not beside another thing's (a slug's min(8)), nor as
// part of another number.
func TestLiteralLine(t *testing.T) {
	words := [][]string{{"password"}, {"min"}, {"len", "length"}}
	tok := numberToken("8")
	src := "const a = 18;\nslug: z.string().min(8),\n\n\n\n\npassword: z.string().min(8).max(255),\n"
	if line, hits := literalLine(src, tok, words); line != 7 || hits != 2 {
		t.Errorf("line %d hits %d", line, hits)
	}
	contract := "password: {\n  type: 'string',\n  minLength: 8,\n}"
	if line, _ := literalLine(contract, tok, words); line != 3 {
		t.Errorf("contract line %d", line)
	}
	if line, _ := literalLine("slug: z.string().min(8)", tok, words); line != 0 {
		t.Errorf("another thing's number: line %d", line)
	}
	if line, _ := literalLine("password: v0.8 min", tok, words); line != 0 {
		t.Errorf("part of a number: line %d", line)
	}
	// only one concept with code words: its word alone is enough
	if line, _ := literalLine("password.length >= 8", tok, words[:1]); line != 1 {
		t.Errorf("one concept: line %d", line)
	}
}
