package cards

import (
	"strings"

	"github.com/forgen-team/atlas/internal/evidence"
)

// Claim forms (claims.form, atlas.md §9-5): what kind of sentence a claim
// is, decided when it is stored. fact, quote and test sentences repeat what
// the code says and are checked by the machine (AutoConfirmed); rule and
// term need a person.
const (
	FormFact  = "fact"  // 컴포넌트 사실: the graph's sentences ("이 컴포넌트는 코드 파일 n개 …", "HTTP 요청 `/x` 를 보낸다")
	FormQuote = "quote" // 문구 인용: "오류 문구: '…'" / "Error message: '…'" (internal/policy messageLabel)
	FormTest  = "test"  // 테스트 이름: "테스트: '…'" / "Test: '…'"
	FormRule  = "rule"  // 조건·값 규칙 and anything else (narrated or written by people)
	FormTerm  = "term"  // 용어 짝: a term card's claims
)

// Forms lists the forms.
var Forms = []string{FormFact, FormQuote, FormTest, FormRule, FormTerm}

// quotePrefixes start the policy extractor's message sentences (Korean and
// English workspaces); testPrefixes its test-name sentences.
var (
	quotePrefixes = []string{"오류 문구: ", "응답 문구: ", "안내 문구: ", "Error message: ", "Response message: ", "Notice message: "}
	testPrefixes  = []string{"테스트: ", "Test: "}
)

// factPrefixes start the graph's claim sentences (internal/graph claimSpecs),
// Korean and English; export sentences end with factSuffixes
// ("`Name` 를 내보낸다." / "Exports `Name`, used by other components.").
var (
	factPrefixes = []string{"이 컴포넌트는 코드 파일 ", "라우트 `", "DB 표 `", "HTTP 요청 `",
		"This component has ", "Registers route `", "Defines DB table `", "Sends HTTP request `", "Exports `"}
	factSuffixes = []string{"` 를 내보내고 다른 컴포넌트가 쓴다.", "` 를 내보낸다."}
)

// FactSentence reports whether text is one of the graph's sentences about a
// component (machine-checked facts, written again on every graph run).
func FactSentence(text string) bool {
	if hasAnyPrefix(text, factPrefixes) {
		return true
	}
	if !strings.HasPrefix(text, "`") {
		return false
	}
	for _, s := range factSuffixes {
		if strings.HasSuffix(text, s) {
			return true
		}
	}
	return false
}

// ClassifyForm decides a claim's form from its card kind and sentence — the
// same rule as migration 330 for claims stored before the column existed.
func ClassifyForm(cardKind, text string) string {
	switch {
	case cardKind == "term":
		return FormTerm
	case hasAnyPrefix(text, testPrefixes):
		return FormTest
	case hasAnyPrefix(text, quotePrefixes):
		return FormQuote
	case cardKind == "system" && FactSentence(text):
		return FormFact
	}
	return FormRule
}

func hasAnyPrefix(s string, prefixes []string) bool {
	for _, p := range prefixes {
		if strings.HasPrefix(s, p) {
			return true
		}
	}
	return false
}

// autoConfirms reports whether a new claim is checked by the machine
// (decision 14): a fact whose evidence is all code (the graph counts and
// extracts it from the code, so its numbers are not in the quote), or a
// quote / test whose every evidence holds every literal. Orphaned evidence
// never confirms.
func autoConfirms(form string, evs []evidence.Evidence, checks []evidence.Verification) bool {
	if len(evs) == 0 {
		return false
	}
	for i, ev := range evs {
		if ev.State == evidence.StateOrphaned {
			return false
		}
		switch form {
		case FormFact:
			if ev.Kind != evidence.KindCodeSpan {
				return false
			}
		case FormQuote, FormTest:
			if !checks[i].OK {
				return false
			}
		default:
			return false
		}
	}
	return true
}
