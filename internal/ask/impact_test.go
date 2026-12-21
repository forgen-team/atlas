package ask

import (
	"strings"
	"testing"

	"github.com/forgen-team/atlas/internal/ask/asktest"
	"github.com/forgen-team/atlas/internal/evidence"
	"github.com/forgen-team/atlas/internal/outlang"
	"github.com/forgen-team/atlas/internal/redact"
)

// Impact questions are told apart from "how does it work" questions: an
// impact word, or the asker changing code — not the app's own action
// ("취소하면 어디가 바뀌어" asks what cancelling does).
func TestImpactQuestion(t *testing.T) {
	cases := map[string]bool{
		"접수에서 여권번호 추가하면 어디까지 여파가 닿을까?":                            true,
		"환자 테이블을 바꾸면 영향 받는 곳은?":                                   true,
		"이 함수 고치면 어디가 깨질까":                                        true,
		"내가 접수 화면에 항목을 추가하면 뭘 같이 고쳐야 해?":                          true,
		"결제 테이블에 컬럼 추가하면 어디를 봐야 해":                                true,
		"If I add a passport number at reception, what breaks?":   true,
		"What would renaming the status column affect?":           true,
		"if we change the order total, where else should we look": true,
		"취소하면 어디가 바뀌어":                                            false,
		"주문을 추가하면 재고가 줄어드나":                                       false,
		"로그인은 어떻게 동작하나":                                           false,
		"How does order payment work?":                            false,
		"Where are refunds created?":                              false,
		"환불 한도는 얼마인가":                                             false,
	}
	for q, want := range cases {
		if got := impactQuestion(q); got != want {
			t.Errorf("impactQuestion(%q) = %v, want %v", q, got, want)
		}
	}
}

// The impact words and change verbs are what the question asks, not what it
// is about: they leave the concepts (all stay when nothing else would).
func TestSubjectConcepts(t *testing.T) {
	got := subjectConcepts(Concepts("접수에서 여권번호 추가하면 어디까지 여파가 닿을까?", nil))
	var keys []string
	for _, c := range got {
		keys = append(keys, c.Key)
	}
	if strings.Join(keys, " ") != "접수 여권" {
		t.Errorf("concepts %v, want 접수 여권", keys)
	}
	only := Concepts("영향", nil)
	if len(subjectConcepts(only)) != len(only) {
		t.Errorf("nothing else left: keep %v", only)
	}
	// "여권번호" split into 여권 + 번호: the tail 번호 names no data (every
	// table has a number) — neither a concept nor a term matching columns
	split := []Concept{{Key: "접수", Terms: []string{"접수", "reception"}}, {Key: "여권", Terms: []string{"여권", "passport", "number"}}, {Key: "번호", Terms: []string{"번호", "number"}}}
	keys = nil
	for _, c := range subjectConcepts(split) {
		keys = append(keys, c.Key)
	}
	if strings.Join(keys, " ") != "접수 여권" {
		t.Errorf("concepts %v, want 접수 여권", keys)
	}
	terms := searcher{concepts: subjectConcepts(split)}.subjectTerms()
	if contains(terms, "number") || contains(terms, "번호") || !contains(terms, "passport") {
		t.Errorf("subject terms %v", terms)
	}
}

// The table whose data the question adds comes first: a person's attribute
// goes to the person table even when the flow's own table scores higher
// (and a number column matched it); a field of an unknown owner prefers the
// person table a little; other questions leave the scores alone.
func TestScoreSubject(t *testing.T) {
	for _, c := range []struct {
		question string
		want     int // patients' score after
	}{
		{"접수에서 여권번호 추가하면 어디까지 여파가 닿을까?", 8 + 12},
		{"If I add a passport number at reception, what breaks?", 8 + 12},
		{"접수에서 메모코드 추가하면 어디가 깨질까", 8 + 4},
		{"접수 화면이 바뀌면 어디가 깨질까", 8},
	} {
		byName := map[string]*tableCand{
			"appointments": {name: "appointments", score: 14, why: []string{"column", "read", "write", "entry"}},
			"patients":     {name: "patients", score: 8, why: []string{"read", "write"}},
			"users":        {name: "users"},
		}
		searcher{question: c.question}.scoreSubject(byName, []string{"appointments", "patients", "users"})
		if byName["patients"].score != c.want || byName["users"].score != 0 || byName["appointments"].score != 14 {
			t.Errorf("%q: patients %d (want %d), users %d, appointments %d", c.question,
				byName["patients"].score, c.want, byName["users"].score, byName["appointments"].score)
		}
	}
}

// The impact map of the desk workspace: the reception table the question
// names and the patients table written with it, each with its places across
// both repositories, every listed place pointing at pack evidence.
func TestImpactPackMap(t *testing.T) {
	d := deskWorkspace(t)
	p, err := BuildPack(ctx, d, ws, "접수에서 여권번호 추가하면 어디까지 여파가 닿을까?")
	if err != nil {
		t.Fatal(err)
	}
	if p.Intent != IntentImpact || p.Impact == nil {
		t.Fatalf("intent %q impact %+v", p.Intent, p.Impact)
	}
	tables := map[string]ImpactTable{}
	for _, tb := range p.Impact.Tables {
		tables[tb.Name] = tb
	}
	pt, ok := tables["patients"]
	if !ok || !contains(pt.Why, "subject") || p.Impact.Tables[0].Name != "patients" {
		t.Fatalf("patients (whose passport) must come first: %+v", p.Impact.Tables)
	}
	if _, ok := tables["receptions"]; !ok {
		t.Errorf("receptions (named by the question) missing: %+v", p.Impact.Tables)
	}
	kinds, repos, writes, types := map[string]int{}, map[string]bool{}, []string{}, []string{}
	for _, pl := range pt.Places {
		switch pl.Kind {
		case PlaceWrite:
			writes = append(writes, symbolName(pl.Symbol)+" "+pl.Op)
		case PlaceType:
			types = append(types, symbolName(pl.Symbol))
		}
		kinds[pl.Kind]++
		repos[pl.Source] = true
		if pl.Ref == "" {
			t.Errorf("place without evidence: %+v", pl)
			continue
		}
		it, ok := p.Find(pl.Ref)
		if !ok || it.Evidence.Locator.Path != pl.Path {
			t.Errorf("place %+v points at %+v", pl, it.Evidence.Locator)
		}
	}
	if kinds[PlaceDefine] != 2 || kinds[PlaceRead] < 2 || kinds[PlaceMigration] != 1 {
		t.Errorf("places by kind %v", kinds)
	}
	// the tablet check-in looks the patient up, then inserts: a write
	if strings.Join(writes, ", ") != "createReception insert, checkInFromTablet insert" {
		t.Errorf("writes %v", writes)
	}
	// the request type the writer imports, not the billing notice named alike
	if strings.Join(types, ", ") != "PatientBody" {
		t.Errorf("types %v", types)
	}
	// createReception writes both tables: listed once, under the first
	seen := map[string]int{}
	for _, tb := range p.Impact.Tables {
		for _, pl := range tb.Places {
			seen[pl.Source+" "+pl.Path+" "+pl.Symbol]++
		}
	}
	for k, n := range seen {
		if n > 1 {
			t.Errorf("%s listed %d times", k, n)
		}
	}
	if !repos["desk-api"] || !repos["billing-api"] {
		t.Errorf("the places must cross repositories: %v", repos)
	}
	for _, c := range p.Concepts {
		if impactConcept(c.Key) {
			t.Errorf("impact word left as a concept: %+v", c)
		}
	}
	prompt, _ := prompt(p, redact.Denylist{})
	for _, want := range []string{"Impact map found by static analysis", "- table patients", "read (select): billing-api src/invoice.ts printInvoice [E"} {
		if !strings.Contains(prompt, want) {
			t.Errorf("prompt lacks %q:\n%s", want, prompt)
		}
	}
}

// A "how does it work" question on the same workspace stays as it was: no
// intent, no impact map, no impact evidence.
func TestHowQuestionHasNoImpact(t *testing.T) {
	d := deskWorkspace(t)
	for _, q := range []string{"접수는 어떻게 처리하나", "환자 접수 등록은 어떻게 하나", "How are receptions created?"} {
		p, err := BuildPack(ctx, d, ws, q)
		if err != nil {
			t.Fatal(err)
		}
		if p.Intent != "" || p.Impact != nil {
			t.Errorf("%q: intent %q impact %+v", q, p.Intent, p.Impact)
		}
		for _, it := range p.Items {
			if it.Source == SourceImpact {
				t.Errorf("%q: impact evidence %+v", q, it.Evidence.Locator)
			}
		}
	}
}

// The impact rules join the system prompt only for an impact question.
func TestImpactContract(t *testing.T) {
	plain, impact := contractFor(outlang.KO, false), contractFor(outlang.KO, true)
	if strings.Contains(plain, "impact") || plain != outlang.KO.Fill(withHero(contract)) {
		t.Errorf("a plain question's contract changed:\n%s", plain)
	}
	for _, want := range []string{`role "change"`, `role "check"`, `role "safe"`, "impact map", "unknowns"} {
		if !strings.Contains(impact, want) {
			t.Errorf("impact contract lacks %q", want)
		}
	}
	if !strings.HasSuffix(strings.TrimSpace(impact), strings.TrimSpace(contract[strings.Index(contract, "Output:"):])) {
		t.Errorf("the output schema must stay last:\n%s", impact)
	}
}

// End to end with the fake model: an impact question gets the impact rules,
// and the change / check sentences keep their roles after verification.
func TestImpactAnswerRoles(t *testing.T) {
	d := deskWorkspace(t)
	var sawImpact bool
	e, f := engine(t, d, func(user string) string {
		sawImpact = strings.Contains(user, "Impact map")
		mig, inv := asktest.Ref(user, "0001_patients.sql"), asktest.Ref(user, "invoice.ts")
		return output(
			map[string]any{"role": "answer", "text": "환자 정보가 접수와 청구서까지 닿는다.", "evidenceIds": []string{mig, inv}},
			map[string]any{"role": "change", "text": "`patients` 를 만드는 마이그레이션도 함께 바꿔야 한다.", "evidenceIds": []string{mig}},
			map[string]any{"role": "check", "text": "`printInvoice` 는 `patients` 를 읽어 청구서를 만든다.", "evidenceIds": []string{inv}},
		)
	}, true)
	turn, err := e.Ask(ctx, Input{Question: "접수에서 여권번호 추가하면 어디까지 여파가 닿을까?", NoSave: true}, func(Event) {})
	if err != nil {
		t.Fatal(err)
	}
	if !sawImpact || !strings.Contains(f.LastSystem(), `role "change"`) {
		t.Fatalf("impact map in prompt %v, system:\n%s", sawImpact, f.LastSystem())
	}
	roles := map[string]string{}
	for _, c := range turn.Answer.Claims {
		roles[c.Role] = c.Grade
	}
	if roles[RoleChange] != evidence.GradeCode || roles[RoleCheck] != evidence.GradeCode {
		t.Errorf("roles %v, claims %+v removed %+v", roles, turn.Answer.Claims, turn.Answer.Removed)
	}
}
