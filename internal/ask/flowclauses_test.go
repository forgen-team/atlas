package ask

import (
	"fmt"
	"testing"

	"github.com/forgen-team/atlas/internal/flow"
)

// TestSentences: a question is split at its sentence ends; empty pieces go.
func TestSentences(t *testing.T) {
	got := sentences("환자를 부르면 어떻게 돼? 수리가 끝나면 수금으로 넘어가?  \n뭘 저장해.")
	if fmt.Sprint(got) != "[환자를 부르면 어떻게 돼 수리가 끝나면 수금으로 넘어가 뭘 저장해]" {
		t.Errorf("sentences %q", got)
	}
	if got := sentences("수금에서 무슨 값들을 입력해야 돼?"); len(got) != 1 {
		t.Errorf("one sentence: %q", got)
	}
}

// TestClauseConcepts: a sentence keeps the concepts it names itself; one
// naming only verbs or broad words ("어떤 값들을 넣고 어디에 저장돼") names
// no step of its own.
func TestClauseConcepts(t *testing.T) {
	cs := []Concept{{Key: "대기", Terms: []string{"waiting", "대기"}}, {Key: "부르", Terms: []string{"call", "부르"}},
		{Key: "수금", Terms: []string{"receipt", "수금"}}, {Key: "저장", Terms: []string{"save", "저장"}}}
	got := clauseConcepts(cs, "대기 중인 환자를 부르면 어디에 저장돼")
	if len(got) != 3 || got[0].Key != "대기" || got[1].Key != "부르" || got[2].Key != "저장" {
		t.Errorf("first sentence %+v", got)
	}
	if got := clauseConcepts(cs, "어떤 값들을 넣고 어디에 저장돼"); got != nil {
		t.Errorf("a sentence of verbs only names no step: %+v", got)
	}
}

// TestClauseStart: a sentence's own chain joins as a further start unless it
// is the picked chain or the branch already shown, or (for a question not
// about reading) a GET.
func TestClauseStart(t *testing.T) {
	mk := func(label string) *traced { return &traced{key: "be:" + label, seed: flow.Seed{Label: label}} }
	shown := map[string]bool{"be:POST /receipts": true}
	if clauseStart(mk("POST /receipts"), shown, intentCreate) {
		t.Errorf("the picked chain again")
	}
	if clauseStart(mk("GET /waiting"), shown, intentCreate) {
		t.Errorf("a GET for a question about doing")
	}
	if !clauseStart(mk("GET /waiting"), shown, intentRead) || !clauseStart(mk("POST /waiting/:id/call"), shown, intentCreate) {
		t.Errorf("a sentence's own chain")
	}
	if clauseStart(nil, shown, intentCreate) {
		t.Errorf("nil")
	}
}
