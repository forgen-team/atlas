package impact

import (
	"database/sql"
	"slices"
	"strings"
	"testing"
)

func card(t *testing.T, db *sql.DB, id string, archived bool) {
	t.Helper()
	var at any
	if archived {
		at = "2026-01-03"
	}
	run(t, db, `INSERT INTO cards (id, workspace_id, kind, title, body_json, grade, status, origin, snapshot_group, created_at, updated_at, archived_at)
		VALUES (?, ?, 'policy', ?, '{}', 'code', 'confirmed', 'extracted', 'g', '2026-01-02', '2026-01-02', ?)`, id, wsID, "규칙 "+id, at)
}

func cardLink(t *testing.T, db *sql.DB, id, kind, to string) {
	t.Helper()
	run(t, db, `INSERT INTO links (workspace_id, from_kind, from_id, to_kind, to_id, rel, method) VALUES (?, 'card', ?, ?, ?, 'implements', 'static')`, wsID, id, kind, to)
}

func cardEvidence(t *testing.T, db *sql.DB, id, source, path string) {
	t.Helper()
	run(t, db, `INSERT INTO evidence (id, workspace_id, kind, source_id, locator_json, quote, content_version, derived_from, captured_at)
		VALUES (?, ?, 'code_span', ?, json_object('path', ?, 'startLine', 1), 'x', 'v', 'x', '2026-01-02')`, "E_"+id, wsID, source, path)
	run(t, db, `INSERT INTO claims (id, card_id, ord, text, grade, status) VALUES (?, ?, 0, 'x', 'code', 'confirmed')`, "CL_"+id, id)
	run(t, db, `INSERT INTO claim_evidence (claim_id, evidence_id, verify_json) VALUES (?, ?, '{}')`, "CL_"+id, "E_"+id)
}

// TestPoliciesOfTheChangedFile: a changed symbol brings the policy cards of
// its own file — on another symbol of it, on the file, with evidence in it —
// after the cards on the symbol itself; a reached file does not.
func TestPoliciesOfTheChangedFile(t *testing.T) {
	db := fixture(t, "")
	for _, c := range []string{"P_SYM", "P_CONST", "P_FILE", "P_EV", "P_ROUTE", "P_ROUTE_OTHER", "P_TSX", "P_FE", "P_OLD"} {
		card(t, db, c, c == "P_OLD")
	}
	cardLink(t, db, "P_SYM", "symbol", "src/pay/service.ts#calcDiscount")
	cardLink(t, db, "P_CONST", "symbol", "src/pay/service.ts#RATE")
	cardLink(t, db, "P_FILE", "file", "src/pay/service.ts")
	cardEvidence(t, db, "P_EV", srcBE, "src/pay/service.ts")
	cardLink(t, db, "P_ROUTE", "symbol", "src/pay/routes.ts#payRoute")
	cardLink(t, db, "P_ROUTE_OTHER", "symbol", "src/pay/routes.ts#other")
	cardLink(t, db, "P_TSX", "symbol", "src/pay/service.tsx#calcDiscount")
	cardEvidence(t, db, "P_FE", srcFE, "src/pay/service.ts")
	cardLink(t, db, "P_OLD", "symbol", "src/pay/service.ts#RATE")

	g, err := Analyze(ctx, db, Input{Kind: KindSymbols, Targets: []string{"src/pay/service.ts#calcDiscount"}})
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, p := range g.Policies {
		got = append(got, p.CardID+" "+p.Node+" "+p.Method)
	}
	want := []string{
		"P_SYM s101 static", "P_ROUTE s102 static",
		"P_CONST s101 same_file", "P_EV s101 same_file", "P_FILE s101 same_file",
	}
	if !slices.Equal(got, want) {
		t.Errorf("policies =\n  %v\nwant\n  %v", got, want)
	}
}

// TestPolicyTitlesAreTheListHeadlines (R4-S3): a related policy card shows
// the title the card list shows (its summary), not the code-shaped title;
// without a summary, the title in words as before.
func TestPolicyTitlesAreTheListHeadlines(t *testing.T) {
	db := fixture(t, "")
	card(t, db, "P_SYM", false)
	card(t, db, "P_PLAIN", false)
	run(t, db, `UPDATE cards SET title = ?, summary = ? WHERE id = 'P_SYM'`,
		"delete: id === ROOT_ROLE_ID → error 'no'", "Delete role: refused for the root role (id 1)")
	cardLink(t, db, "P_SYM", "symbol", "src/pay/service.ts#calcDiscount")
	cardLink(t, db, "P_PLAIN", "file", "src/pay/service.ts")

	g, err := Analyze(ctx, db, Input{Kind: KindSymbols, Targets: []string{"src/pay/service.ts#calcDiscount"}})
	if err != nil {
		t.Fatal(err)
	}
	titles := map[string]string{}
	for _, p := range g.Policies {
		titles[p.CardID] = p.Title
	}
	if titles["P_SYM"] != "Delete role: refused for the root role (id 1)" {
		t.Errorf("P_SYM title = %q, want the summary the list shows", titles["P_SYM"])
	}
	if titles["P_PLAIN"] == "" || strings.Contains(titles["P_PLAIN"], "===") {
		t.Errorf("P_PLAIN title = %q", titles["P_PLAIN"])
	}
}

// TestPoliciesOfTheRequestType (oss-r7 N16): changing a function brings the
// input rules of the type it takes (`calcDiscount(p: Payment)`), even though
// the type is what it uses, not what uses it. A changed file (no function)
// and a reached function's types do not.
func TestPoliciesOfTheRequestType(t *testing.T) {
	db := fixture(t, "")
	card(t, db, "P_REQ", false)
	cardLink(t, db, "P_REQ", "symbol", "src/types/payment.ts#Payment")

	g, err := Analyze(ctx, db, Input{Kind: KindSymbols, Targets: []string{"src/pay/service.ts#calcDiscount"}})
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, p := range g.Policies {
		got = append(got, p.CardID+" "+p.Node+" "+p.Method)
	}
	if want := []string{"P_REQ s101 request_type"}; !slices.Equal(got, want) {
		t.Errorf("policies = %v, want %v", got, want)
	}

	g, err = Analyze(ctx, db, Input{Kind: KindSymbols, Targets: []string{"src/pay/routes.ts#payRoute"}})
	if err != nil {
		t.Fatal(err)
	}
	if len(g.Policies) != 0 {
		t.Errorf("payRoute takes no Payment: policies = %v", g.Policies)
	}
}
