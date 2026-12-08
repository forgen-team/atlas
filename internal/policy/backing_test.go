package policy

import (
	"database/sql"
	"fmt"
	"reflect"
	"strings"
	"testing"

	"github.com/forgen-team/atlas/internal/id"
)

func TestPhraseCores(t *testing.T) {
	cases := map[string][]string{
		"종료된 패키지만 삭제할 수 있습니다":                                   {"종료된 패키지만 삭제할 수"},
		"이미 등록된 그룹 아이디입니다.":                                     {"이미 등록된 그룹 아이디"}, // copula stripped, the noun kept
		"오늘 이전 날짜에는 일정을 추가할 수 없습니다.":                            {"오늘 이전 날짜에는 일정을 추가할 수"},
		"임시 저장본은 최대 ${MAX}개까지 저장할 수 있습니다. 사용하지 않는 저장본을 삭제해주세요.": {"사용하지 않는 저장본을"},
		"'콜 메모는 고객 메모 API 로 저장하지 않습니다'":                         {"콜 메모는 고객 메모 API 로 저장하지"},
		"권한이 없습니다.":      nil, // one word left: no rule of its own
		"관리자에게 문의해 주세요.": nil,
		"차단된 쇼핑몰입니다.":    nil, // too short
	}
	for in, want := range cases {
		if got := phraseCores(in); !reflect.DeepEqual(got, want) {
			t.Errorf("phraseCores(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestProbeWords(t *testing.T) {
	for l, want := range map[string]string{"'TERMINATE'": "TERMINATE", "'PENDING_PAYMENT'": "PENDING_PAYMENT", "'횟수차감형'": "횟수차감형",
		"'card'": "", "'콜'": "", "TERMINATE": "", "'수정 중'": "", "'40710'": ""} {
		if got := literalCode(l); got != want {
			t.Errorf("literalCode(%s) = %q, want %q", l, got, want)
		}
	}
	for idt, want := range map[string]bool{"preventCouponRepeat": true, "token_use": true, "rrn_first7": true,
		"length": false, "status": false, "Date": false, "ACTIVE": false} {
		if got := specificIdent(idt); got != want {
			t.Errorf("specificIdent(%s) = %v", idt, got)
		}
	}
	if !phraseIn("거부 문구: 「종료된 패키지만 삭제할 수 있다」", "종료된 패키지만 삭제할 수") || phraseIn("미종료된 패키지만", "종료된 패키지만") {
		t.Error("phraseIn: a phrase may not start inside a word")
	}
	if !statedWord("`confirmByDdmd` 분기", "confirmByDdmd") || statedWord("confirmByDdmdAll", "confirmByDdmd") {
		t.Error("statedWord: whole names only")
	}
}

// addItem stores an outside item (a PR, an issue) with its FTS row.
func addItem(t *testing.T, db *sql.DB, src, kind, title, body string) string {
	t.Helper()
	rid := id.New()
	mustExec(t, db, `INSERT INTO raw_items (id, source_id, kind, external_id, title, body, body_hash) VALUES (?, ?, ?, ?, ?, ?, 'h')`,
		rid, src, kind, rid, title, body)
	mustExec(t, db, `INSERT INTO raw_items_fts (rowid, title, body) SELECT rowid, title, body FROM raw_items WHERE id = ?`, rid)
	return rid
}

const packageRules = `export function restartPackage(현재상태: string) {
  // 종료 상태가 아닌 패키지는 재시작 불가
  if (현재상태 !== 'TERMINATE') throw new InvalidParameterError('종료 상태가 아닌 패키지는 재시작할 수 없습니다')
  return 1
}

export function deletePackage(현재상태: string) {
  if (현재상태 === 'ACTIVE') throw new InvalidParameterError('종료된 패키지만 삭제할 수 있습니다')
  return 1
}

export function denyUser(role: string) {
  if (role !== 'admin') throw new ForbiddenError('권한이 없습니다')
  return 1
}
`

// A ticket that writes the rule in other endings backs it (phrase); a name
// every PR uses, a status word every file uses and a two-word message do not.
func TestBackingByTicketsAndPRs(t *testing.T) {
	db := openDB(t)
	app := addSource(t, db, "app")
	putSnapshot(t, db, app, "c1", map[string]string{"src/customers/packages.ts": packageRules},
		[]sym{{"src/customers/packages.ts", "restartPackage", 1, 5}, {"src/customers/packages.ts", "deletePackage", 7, 10},
			{"src/customers/packages.ts", "denyUser", 12, 15}})
	for i := range 12 { // ACTIVE is codebase vocabulary
		putFile(t, db, app, fmt.Sprintf("src/other/s%d.ts", i), "export const S = 'ACTIVE'\n")
	}
	jira := addSource(t, db, "jira")
	addItem(t, db, jira, "issue", "패키지 재시작", "종료 상태가 아닌 패키지는 재시작할 수 없다 (운영 요청)")
	addItem(t, db, jira, "issue", "상태 표", "현재 `ACTIVE` 87명")
	for i := range maxProbeItems + 1 {
		addItem(t, db, jira, "pr", fmt.Sprintf("PR %d", i), "권한이 없습니다 → ForbiddenError 로 통일")
	}
	run(t, db)
	restart := candidateBy(t, db, "#restartPackage")
	kinds := map[string]string{}
	for _, d := range restart.Docs.Matches {
		kinds[d.Kind] = d.Probe
		if d.Kind == "phrase" && !strings.HasPrefix(d.Where, "issue:") {
			t.Errorf("phrase hit should be the issue: %+v", d)
		}
	}
	if kinds["phrase"] != "종료 상태가 아닌 패키지는 재시작할 수" {
		t.Fatalf("restart rule should be backed by the issue phrase: %+v", restart.Docs.Matches)
	}
	if restart.Breakdown["docs"] != docWeight {
		t.Errorf("a backed rule gets the document weight: %v", restart.Breakdown)
	}
	for _, c := range []string{"#deletePackage", "#denyUser"} {
		if got := candidateBy(t, db, c); len(got.Docs.Matches) != 0 || got.Breakdown["docs"] != 0 {
			t.Errorf("%s: ACTIVE (12 code files) and 권한이 없습니다 (two words, %d items) back nothing: %+v", c, maxProbeItems+1, got.Docs.Matches)
		}
	}
	// the document check runs again on the next run (a card exists now) and finds the same
	run(t, db)
	if again := candidateBy(t, db, "#restartPackage"); !reflect.DeepEqual(again.Docs, restart.Docs) || again.Score != restart.Score {
		t.Errorf("second run: %+v / %v, want %+v / %v", again.Docs, again.Score, restart.Docs, restart.Score)
	}
}

// putFile adds one file to the latest snapshot of a source (code_fts too).
func putFile(t *testing.T, db *sql.DB, sourceID, path, content string) {
	t.Helper()
	var snap string
	if err := db.QueryRow(`SELECT id FROM snapshots WHERE source_id = ? ORDER BY taken_at DESC LIMIT 1`, sourceID).Scan(&snap); err != nil {
		t.Fatal(err)
	}
	mustExec(t, db, `INSERT OR IGNORE INTO file_blobs (content_hash, content) VALUES (?, ?)`, "h-"+path, content)
	res := mustExec(t, db, `INSERT INTO files (snapshot_id, path, lang, lines, content_hash) VALUES (?, ?, 'typescript', 1, ?)`, snap, path, "h-"+path)
	fid, _ := res.LastInsertId()
	mustExec(t, db, `INSERT INTO code_fts (rowid, path, content) VALUES (?, ?, ?)`, fid, path, content)
}

// The probes of one candidate, and a probe shared by more than
// maxProbeOwners checked candidates is dropped.
func TestBackerOwners(t *testing.T) {
	cand := func(sym, msg string) *Candidate {
		return &Candidate{Symbol: "a.ts#" + sym, Signals: []Signal{{Kind: SigCondition, Text: "x.token_use !== 'access'", Message: msg,
			Literals: []string{"'PENDING_PAYMENT'"}}}}
	}
	ps := candidateProbesOut(cand("verifyAccessToken", "허용된 앱 클라이언트의 토큰이 아닙니다. 다시 로그인해 주세요"))
	var got []string
	for _, p := range ps {
		got = append(got, p.kind+":"+p.text)
	}
	want := []string{"phrase:허용된 앱 클라이언트의 토큰이", "code_value:PENDING_PAYMENT", "identifier:token_use", "identifier:verifyAccessToken"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("probes = %q, want %q", got, want)
	}
	b := newBacker(nil, []*Candidate{cand("a1", ""), cand("a2", ""), cand("a3", "")})
	if b.owners["PENDING_PAYMENT"] != 3 || b.owners["token_use"] != 3 {
		t.Fatalf("owners = %v", b.owners)
	}
}
