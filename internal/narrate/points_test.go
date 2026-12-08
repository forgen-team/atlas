package narrate

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"regexp"
	"strings"
	"testing"

	"github.com/forgen-team/atlas/internal/cards"
	"github.com/forgen-team/atlas/internal/egress"
	"github.com/forgen-team/atlas/internal/evidence"
	"github.com/forgen-team/atlas/internal/llm"
)

var reTarget = regexp.MustCompile(`### (T[0-9]+) — (\S+)`)

// byTask answers each point by the task line of its system prompt.
func byTask(t *testing.T, answers map[string]func(user string) string) func(int, string, string) string {
	return func(_ int, system, user string) string {
		for task, fn := range answers {
			if strings.Contains(system, task) {
				return fn(user)
			}
		}
		t.Errorf("unexpected system prompt %.80q", system)
		return "{}"
	}
}

// L1 marks the PR as holding a decision, then L3 narrates its link chain
// into a decision card whose cited chain items are saved as evidence.
func TestL1ThenL3Decision(t *testing.T) {
	db := openDB(t)
	exec(t, db, `INSERT INTO sources (id, workspace_id, kind, name, config_json) VALUES ('bb', ?, 'bitbucket', 'bb', '{}'), ('jr', ?, 'jira', 'jira', '{}')`, ws, ws)
	exec(t, db, `INSERT INTO raw_items (id, source_id, kind, external_id, title, body, body_hash, created_at, updated_at) VALUES
		('pr12', 'bb', 'pr', '12', '할인 정률 변경', '정률을 30%로 바꾼다. SHOP-5 참고', 'h1', '2026-03-01', '2026-03-02'),
		('c1', 'bb', 'pr_comment', '901', '', 'LGTM', 'h2', '2026-03-01', '2026-03-01'),
		('iss5', 'jr', 'issue', 'SHOP-5', '정률 변경', '고시 개정으로 정률을 30%로 바꿔야 한다', 'h3', '2026-02-01', '2026-02-01')`)
	exec(t, db, `UPDATE raw_items SET parent_external_id = '12' WHERE id = 'c1'`)
	exec(t, db, `INSERT INTO links (workspace_id, from_kind, from_id, to_kind, to_id, rel, method, evidence_id) VALUES (?, 'pr', 'pr12', 'issue_key', 'SHOP-5', 'references', 'text_ref', 'pr12')`, ws)
	f := newFake(t, byTask(t, map[string]func(string) string{
		"Task: judge each original PR": func(user string) string {
			var out []string
			for _, m := range reTarget.FindAllStringSubmatch(user, -1) {
				out = append(out, fmt.Sprintf(`{"target":%q,"hasDecision":%v,"hasPolicy":true,"topics":["정률","없는주제"]}`, m[1], m[2] == "PR"))
			}
			return items(out...)
		},
		"Task: sum up the decision": func(user string) string {
			if !strings.Contains(user, `E3 [issue SHOP-5`) {
				t.Errorf("chain pack:\n%s", user)
			}
			return items(`{"target":"T1","what":{"text":"PR #12 에서 정률을 30% 로 바꾸기로 했다.","evidenceIds":["E1"]},
				"why":{"text":"고시 개정 때문이다.","evidenceIds":["E3"]},
				"alternatives":[{"text":"정률 40% 안도 검토했다.","evidenceIds":["E2"]}],"claims":[],"unknowns":[]}`)
		},
	}))
	c := client(t, db, f, nil)
	res := runPoints(t, db, c, llm.L1, llm.L3)
	if l1, l3 := res.Points[0], res.Points[1]; l1.Done != 2 || l3.Done != 1 || l3.Kept != 2 || l3.Dropped != 1 {
		t.Fatalf("L1 %+v L3 %+v", l1, l3)
	}
	if n := count(t, db, `SELECT COUNT(*) FROM narrate_flags WHERE has_decision = 1 AND item_id = 'pr12' AND topics_json = '["정률"]'`); n != 1 {
		t.Fatal("PR flags not stored (or a topic not in the text kept)")
	}
	var cardID, raw string
	if err := db.QueryRow(`SELECT id, body_json FROM cards WHERE kind = 'decision' AND origin = 'narrated'`).Scan(&cardID, &raw); err != nil {
		t.Fatal(err)
	}
	var body struct {
		Decision struct {
			What, Why, When string
			Alternatives    []string
			Chain           []string
		}
	}
	if err := json.Unmarshal([]byte(raw), &body); err != nil || body.Decision.Why != "고시 개정 때문이다." || body.Decision.When != "2026-03-01" ||
		len(body.Decision.Alternatives) != 0 || len(body.Decision.Chain) != 2 {
		t.Fatalf("decision body %s", raw)
	}
	card, _ := cards.Get(ctx, db, cardID)
	// "why" has no literal to match, so it (and the card) is graded inferred.
	if len(card.Claims) != 2 || card.Grade != evidence.GradeInferred {
		t.Fatalf("decision claims %d grade %s", len(card.Claims), card.Grade)
	}
	if n := count(t, db, `SELECT COUNT(*) FROM evidence WHERE kind IN ('pr','issue')`); n != 2 {
		t.Fatalf("saved chain evidence %d", n)
	}
	runPoints(t, db, c, llm.L1, llm.L3)
	if f.count() != 2 {
		t.Fatalf("second run sent %d", f.count()-2)
	}
}

func TestL4L5L8(t *testing.T) {
	db := openDB(t)
	_, code, _ := seed(t, db)
	exec(t, db, `INSERT INTO raw_items (id, source_id, kind, external_id, title, body, body_hash) VALUES ('doc1', 'src', 'doc', 'D1', '용어', '할인 금액(discount)은 고객이 내는 금액이다.', 'hd')`)
	docEv, err := evidence.ItemQuote(ctx, db, ws, "doc1", evidence.KindDocSection, "할인 금액(discount)은 고객이 내는 금액이다.")
	if err != nil {
		t.Fatal(err)
	}
	if err := evidence.Save(ctx, db, &docEv); err != nil {
		t.Fatal(err)
	}
	sys := mkCard(t, db, "system", "pay/src", `{"component":{"id":"c1","repo":"pay","name":"src","paths":["src/"]}}`, "`calcDiscount` 가 있다.", code.ID)
	term := mkCard(t, db, "term", "할인 금액", `{"term":{"label":"할인 금액","codeIdentifiers":["discount"],"definition":""}}`, "문서에 `discount` 와 '할인 금액' 이 함께 나온다.", docEv.ID)
	q := mkCard(t, db, "question", "이 할 일은 남아 있나?", `{"question":"이 할 일은 남아 있나?","why":"코드 주석(TODO)"}`, "주석: \"1500\"", code.ID)
	f := newFake(t, byTask(t, map[string]func(string) string{
		"Task: describe a component": func(string) string {
			return items(`{"target":"T1","name":"할인 계산","oneLine":{"text":"` + "`calcDiscount`" + ` 가 할인 금액을 계산한다.","evidenceIds":["E1"]},
				"claims":[{"text":"` + "`MAX_VISITS`" + ` 는 30 이다.","evidenceIds":["E1"]}]}`)
		},
		"Task: define a term": func(string) string {
			return items(`{"target":"T1","definition":{"text":"할인 금액은 고객이 내는 금액이다.","evidenceIds":["E1"]},"identifiers":["discount","customerPay"]}`)
		},
		"Task: rewrite a question": func(string) string {
			return items(`{"target":"T1","question":{"text":"` + "`calcDiscount`" + ` 의 1500 원 기준은 누가 정했나요?","evidenceIds":["E1"]}}`)
		},
	}))
	c := client(t, db, f, nil)
	res := runPoints(t, db, c, llm.L4, llm.L5, llm.L8)
	for _, p := range res.Points {
		if p.Done != 1 {
			t.Fatalf("%+v", p)
		}
	}
	checkBody(t, db, sys, `"name":"할인 계산"`, `"oneLineGrade":"code"`)
	checkBody(t, db, term, `"definition":"할인 금액은 고객이 내는 금액이다."`, `"identifiers":["discount"]`)
	checkBody(t, db, q, `"originalQuestion":"이 할 일은 남아 있나?"`, `"question":"`+"`calcDiscount`"+` 의 1500 원 기준은 누가 정했나요?"`)
	if card, _ := cards.Get(ctx, db, sys); len(card.Claims) != 2 {
		t.Fatalf("system claims %d (oneLine added, MAX_VISITS dropped)", len(card.Claims))
	}
}

func mkCard(t *testing.T, db *sql.DB, kind, title, body, claim, evID string) string {
	t.Helper()
	created, err := cards.Create(ctx, db, cards.NewCard{WorkspaceID: ws, Kind: kind, Title: title, Origin: "extracted", Body: json.RawMessage(body),
		Claims: []cards.NewClaim{{Text: claim, EvidenceIDs: []string{evID}}}})
	if err != nil {
		t.Fatal(err)
	}
	return created.Card.ID
}

func checkBody(t *testing.T, db *sql.DB, cardID string, want ...string) {
	t.Helper()
	card, err := cards.Get(ctx, db, cardID)
	if err != nil {
		t.Fatal(err)
	}
	for _, w := range want {
		if !strings.Contains(string(card.Body), w) {
			t.Errorf("%s body lacks %s: %s", card.Kind, w, card.Body)
		}
	}
}

// Preview counts targets and estimates with egress.Preview's formula; a
// done target is no longer pending.
func TestPreview(t *testing.T) {
	db := openDB(t)
	seed(t, db)
	p, err := Preview(ctx, db, Options{Points: []llm.Point{llm.L2}})
	if err != nil {
		t.Fatal(err)
	}
	pp := p.Points[0]
	if pp.Targets != 1 || pp.Pending != 1 || pp.Calls != 1 || pp.EstInputTokens != contractTokens+estTokens(pp.Bytes) ||
		pp.EstOutputTokens != 800 || pp.EstCostUSD <= 0 || p.ConsentValid || p.Provider != llm.ProviderNone {
		t.Fatalf("preview %+v %+v", p, pp)
	}
	f := newFake(t, func(int, string, string) string { return items(l2Fake) })
	runPoints(t, db, client(t, db, f, nil), llm.L2)
	if p, err = Preview(ctx, db, Options{Points: []llm.Point{llm.L2}}); err != nil || p.Points[0].Pending != 0 || !p.ConsentValid {
		t.Fatalf("after run %+v %v", p, err)
	}
	runs, err := Runs(ctx, db)
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range runs {
		if r.Point == llm.L2 && (r.Done != 1 || r.Calls != 1 || r.InputTokens != 1200 || r.Dropped != 5 || r.Targets != 1) {
			t.Fatalf("runs %+v", r)
		}
	}
}

// The estimate constants are egress.Preview's.
func TestPreviewMatchesEgress(t *testing.T) {
	db := openDB(t)
	_, code, _ := seed(t, db)
	for _, p := range llm.Points {
		res, err := egress.Preview(ctx, db, egress.PreviewRequest{Point: p, EvidenceIDs: []string{code.ID}})
		if err != nil {
			t.Fatal(err)
		}
		if res.EstOutputTokens != outputTokens[p] || res.EstInputTokens != contractTokens+estTokens(res.Bytes) {
			t.Fatalf("%s: egress %d/%d, narrate %d/%d", p, res.EstInputTokens, res.EstOutputTokens, contractTokens+estTokens(res.Bytes), outputTokens[p])
		}
	}
}
