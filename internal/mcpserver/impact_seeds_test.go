package mcpserver

import (
	"encoding/json"
	"strings"
	"testing"
)

// A "what I want to do" sentence starts from the back end its words name —
// the route, the table, the policy card's code — not only from the screen,
// so the result lists APIs and tables, and says why it started there.
func TestImpactTaskStartsFromAPIAndTables(t *testing.T) {
	f := newFixture(t)
	cs := connect(t, Options{DataDir: f.dir})
	sum, body := call(t, cs, "impact", map[string]any{"task": "결제 금액 계산 바꾸기"})
	var start []impactStart
	b, _ := json.Marshal(body["startedFrom"])
	if err := json.Unmarshal(b, &start); err != nil || len(start) == 0 {
		t.Fatalf("startedFrom: %v %s", err, b)
	}
	kinds := map[string]bool{}
	for _, s := range start {
		kinds[s.Kind] = true
		if s.Why == "" || s.Seed == "" {
			t.Errorf("start point without a reason: %+v", s)
		}
	}
	if !kinds["api"] || !kinds["table"] || !kinds["service"] {
		t.Errorf("start kinds %v: %s", kinds, b)
	}
	if !strings.Contains(string(b), "POST /v1/payments") || !strings.Contains(string(b), "table name payments") {
		t.Errorf("reasons: %s", b)
	}
	if !strings.Contains(items(t, body, "apis"), "/v1/payments") || !strings.Contains(items(t, body, "tables"), "payments") {
		t.Errorf("apis %s tables %s", items(t, body, "apis"), items(t, body, "tables"))
	}
	if !strings.Contains(sum, "(API ") || !strings.Contains(sum, "table ") {
		t.Errorf("summary: %s", sum)
	}
}

// Given files, nothing is guessed: no startedFrom.
func TestImpactFilesHaveNoStartReasons(t *testing.T) {
	f := newFixture(t)
	cs := connect(t, Options{DataDir: f.dir})
	_, body := call(t, cs, "impact", map[string]any{"files": []string{"payment/service.ts"}})
	if _, ok := body["startedFrom"]; ok {
		t.Errorf("startedFrom with files: %v", body["startedFrom"])
	}
}

// Translation tables and seed scripts name every word of a sentence; they
// are not where a rule is kept.
func TestLogicFile(t *testing.T) {
	for p, want := range map[string]bool{
		"src/lib/subscription.ts": true, "public/intl/messages/ko-KR.json": false, "scripts/seed/sites/saas.ts": false,
		"config/plans.yaml": false, "src/locales/en.ts": false, "app/models/plan.rb": true,
	} {
		if got := logicFile(p); got != want {
			t.Errorf("%s: %v", p, got)
		}
	}
}
