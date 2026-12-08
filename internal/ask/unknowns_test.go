package ask

import (
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/forgen-team/atlas/internal/evidence"
	"github.com/forgen-team/atlas/internal/i18n"
	"github.com/forgen-team/atlas/internal/id"
	"github.com/forgen-team/atlas/internal/verify"
)

var shipFiles = map[string]string{
	"src/orders/ship.ts":     "export function createShipment(orderId: string) {\n  return queueShipment(orderId);\n}\n",
	"src/payments/charge.ts": "export function chargePayment(orderId: string) {\n  return capture(orderId);\n}\n",
}

// seedShipping adds a code snapshot (orders · payments) and one person who
// changed src/orders/ship.ts 10 days ago; it returns the snapshot and the
// two files as code evidence (ship, charge).
func seedShipping(t *testing.T, d *sql.DB) (string, evidence.Evidence, evidence.Evidence) {
	t.Helper()
	exec := func(q string, args ...any) {
		if _, err := d.Exec(q, args...); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
	}
	src, snap := id.New(), id.New()
	exec(`INSERT INTO sources (id, workspace_id, kind, name, config_json) VALUES (?, ?, 'git', 'shop', '{}')`, src, ws)
	exec(`INSERT INTO snapshots (id, source_id, commit_sha, taken_at, analyzer_version, status) VALUES (?, ?, 'c0ffee', ?, 't', 'done')`, snap, src, id.Now())
	for _, p := range []string{"src/orders/ship.ts", "src/payments/charge.ts"} {
		sum := sha256.Sum256([]byte(shipFiles[p]))
		hash := hex.EncodeToString(sum[:])
		exec(`INSERT OR IGNORE INTO file_blobs (content_hash, content) VALUES (?, ?)`, hash, shipFiles[p])
		res, err := d.Exec(`INSERT INTO files (snapshot_id, path, lang, lines, content_hash) VALUES (?, ?, 'typescript', 3, ?)`, snap, p, hash)
		if err != nil {
			t.Fatal(err)
		}
		fid, _ := res.LastInsertId()
		name, _, _ := strings.Cut(strings.Fields(shipFiles[p])[2], "(")
		exec(`INSERT INTO symbols (file_id, kind, name, symbol_path, start_line, end_line, exported, span_hash) VALUES (?, 'function', ?, ?, 1, 3, 1, '')`, fid, name, p+"#"+name)
	}
	at := time.Now().UTC().AddDate(0, 0, -10).Format(time.RFC3339)
	exec(`INSERT INTO identities (id, workspace_id, display_name) VALUES ('I_ALICE', ?, 'Alice')`, ws)
	exec(`INSERT INTO commits (sha, source_id, author_identity, authored_at, message, is_merge, files_changed) VALUES ('s1', ?, 'I_ALICE', ?, 'ship orders in one batch', 0, 1)`, src, at)
	exec(`INSERT INTO commit_files (source_id, sha, path, added, deleted) VALUES (?, 's1', 'src/orders/ship.ts', 3, 0)`, src)
	exec(`INSERT INTO metrics (workspace_id, subject_kind, subject_id, name, value, window, params_json, computed_at, snapshot_group) VALUES (?, 'file', ?, 'ownership', 1, '90d', '{"identity":"I_ALICE","commits":1}', ?, ?)`,
		ws, src+":src/orders/ship.ts", id.Now(), snap)
	span := func(p string) evidence.Evidence {
		ev, err := evidence.CodeSpan(ctx, d, ws, snap, p, 1, 3, "")
		if err != nil {
			t.Fatal(err)
		}
		return ev
	}
	return snap, span("src/orders/ship.ts"), span("src/payments/charge.ts")
}

// 결정 27: each unknown carries the evidence looked at, what is missing, where to
// look next and who changed that code — and the check drops ids not in the pack,
// names not in the pack or the index, and people not in the history, into Removed.
func TestUnknownDetailsAreChecked(t *testing.T) {
	d := openDB(t)
	snap, ship, charge := seedShipping(t, d)
	pack := Pack{Question: "출고 전에 결제가 취소되면?", SnapshotGroup: snap, Items: []Item{{Ref: "E1", Evidence: ship}, {Ref: "E2", Evidence: charge}}}
	out := modelOutput{Unknowns: []modelUnknown{{
		Question:    "출고 전에 결제가 취소되면 출고 요청도 취소되나?",
		EvidenceIDs: []string{"E1", "E9", "E2"},
		Missing:     "결제 취소 뒤 출고를 멈추는 분기",
		LookNext:    []string{"`chargePayment()`", "src/orders/ship.ts", "refundOrder", "cancelShipment.ts"},
		AskWho:      []string{"Alice", "Bob"},
	}, {
		Question: "결제 수단별 한도는?", Why: "근거에 한도 값이 없음",
	}, {
		// a path as the pack labels write it, a name in the sent evidence's text, a name only in unsent evidence
		Question: "출고 대기열은 언제 비우나?", Missing: "대기열을 비우는 코드",
		LookNext: []string{"shop/src/payments/charge.ts", "queueShipment", "capture"},
	}}}
	a, _, err := Verify(ctx, d, pack, []string{"E1"}, out)
	if err != nil {
		t.Fatal(err)
	}
	if len(a.Unknowns) != 3 {
		t.Fatalf("unknowns %+v", a.Unknowns)
	}
	u := a.Unknowns[0]
	if !reflect.DeepEqual(u.EvidenceIDs, []string{"E1"}) {
		t.Errorf("evidence: only the sent ref stays, got %v", u.EvidenceIDs)
	}
	if u.Missing != "결제 취소 뒤 출고를 멈추는 분기" || u.Why != u.Missing {
		t.Errorf("missing %q why %q", u.Missing, u.Why)
	}
	if !reflect.DeepEqual(u.LookNext, []string{"chargePayment", "src/orders/ship.ts"}) {
		t.Errorf("look next: only indexed names, got %v", u.LookNext)
	}
	if len(u.AskWho) != 1 || u.AskWho[0].Name != "Alice" || u.AskWho[0].Commits != 1 || u.AskWho[0].Window != "90d" {
		t.Errorf("ask who: the person who changed ship.ts lately, got %+v", u.AskWho)
	}
	removed := map[string]string{}
	for _, r := range a.Removed {
		removed[r.Ref] = r.Reason
	}
	want := map[string]string{
		"E9":                i18n.T("srv.ask.removed.unknown_id"),
		"E2":                i18n.T("srv.ask.removed.not_sent"),
		"refundOrder":       i18n.T("srv.ask.removed.unknown_name"),
		"cancelShipment.ts": i18n.T("srv.ask.removed.unknown_name"),
		"Bob":               i18n.T("srv.ask.removed.unknown_person"),
		"capture":           i18n.T("srv.ask.removed.unknown_name"),
	}
	if !reflect.DeepEqual(removed, want) || a.RemovedEvidence != len(want) {
		t.Errorf("removed %v (count %d), want %v", removed, a.RemovedEvidence, want)
	}
	// an unknown written the old way keeps only its question and why
	if old := a.Unknowns[1]; old.Why != "근거에 한도 값이 없음" || old.EvidenceIDs != nil || old.LookNext != nil || old.AskWho != nil || old.Missing != "" {
		t.Errorf("old-style unknown got details: %+v", old)
	}
	if got := a.Unknowns[2].LookNext; !reflect.DeepEqual(got, []string{"shop/src/payments/charge.ts", "queueShipment"}) {
		t.Errorf("look next: repo-prefixed path and a name in the sent evidence, got %v", got)
	}
}

// Answers saved before the details read and write back as question and why only.
func TestOldUnknownJSON(t *testing.T) {
	var u Unknown
	if err := json.Unmarshal([]byte(`{"question":"출고는 언제 시작하나?","why":"근거 없음"}`), &u); err != nil {
		t.Fatal(err)
	}
	b, err := json.Marshal(u)
	if err != nil {
		t.Fatal(err)
	}
	if string(b) != `{"question":"출고는 언제 시작하나?","why":"근거 없음"}` {
		t.Errorf("old unknown round trip: %s", b)
	}
}

// A sentence that failed verification keeps the evidence it cited as "looked at",
// and the people who changed that code lately.
func TestFailedSentenceUnknownKeepsItsEvidence(t *testing.T) {
	d := openDB(t)
	snap, ship, charge := seedShipping(t, d)
	pack := Pack{Question: "출고는 언제 시작하나?", SnapshotGroup: snap, Items: []Item{{Ref: "E1", Evidence: ship}, {Ref: "E2", Evidence: charge}}}
	out := modelOutput{Answer: []sentence{{Sentence: verify.Sentence{Text: "출고는 결제 후 3 일 뒤에 시작한다.", EvidenceIDs: []string{"E1"}}}}}
	a, _, err := Verify(ctx, d, pack, []string{"E1", "E2"}, out)
	if err != nil {
		t.Fatal(err)
	}
	if len(a.Unknowns) != 1 || a.Unknowns[0].FromClaim == "" {
		t.Fatalf("unknowns %+v", a.Unknowns)
	}
	u := a.Unknowns[0]
	if !reflect.DeepEqual(u.EvidenceIDs, []string{"E1"}) || len(u.AskWho) != 1 || u.AskWho[0].Name != "Alice" {
		t.Errorf("failed sentence unknown: %+v", u)
	}
}
