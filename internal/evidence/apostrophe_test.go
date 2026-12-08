package evidence

import "testing"

// An English apostrophe is not a quote mark; real quotes still are, in
// English and in Korean.
func TestApostrophesAreNotQuotes(t *testing.T) {
	for _, c := range []struct {
		claim string
		want  []string // quoted strings
	}{
		{"The user's card isn't saved until it's paid.", nil},
		{"The user’s card isn’t saved.", nil},
		{"The status becomes 'done' when the user's card is paid.", []string{"done"}},
		{"상태가 '완료'로 바뀐다.", []string{"완료"}},
		{"It's 'MAX_VISITS' that caps it.", []string{"MAX_VISITS"}},
	} {
		var got []string
		for _, l := range ExtractLiterals(c.claim) {
			if l.Kind == LitString {
				got = append(got, l.Norm)
			}
		}
		if len(got) != len(c.want) || (len(got) > 0 && got[0] != c.want[0]) {
			t.Errorf("%q: quoted %q, want %q", c.claim, got, c.want)
		}
	}
}
