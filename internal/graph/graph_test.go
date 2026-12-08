package graph_test

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/forgen-team/atlas/internal/cards"
	"github.com/forgen-team/atlas/internal/connector/git"
	"github.com/forgen-team/atlas/internal/evidence"
	"github.com/forgen-team/atlas/internal/extract"
	. "github.com/forgen-team/atlas/internal/graph"
	"github.com/forgen-team/atlas/internal/history"
	"github.com/forgen-team/atlas/internal/outlang"
	"github.com/forgen-team/atlas/internal/snapshot"
	"github.com/forgen-team/atlas/internal/store"
	wsmigrations "github.com/forgen-team/atlas/migrations/workspace"
)

func gitRun(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", append([]string{"-C", dir}, args...)...)
	cmd.Env = append(os.Environ(), "GIT_AUTHOR_NAME=t", "GIT_AUTHOR_EMAIL=t@example.com",
		"GIT_COMMITTER_NAME=t", "GIT_COMMITTER_EMAIL=t@example.com", "GIT_CONFIG_GLOBAL=/dev/null")
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}

func writeFiles(t *testing.T, dir string, files map[string]string) {
	t.Helper()
	for name, content := range files {
		p := filepath.Join(dir, name)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
}

var utilFiles = map[string]string{
	"package.json":            `{"name": "@acme/utilities"}`,
	"src/payment/round.ts":    "export function round(x: number): number {\n  return Math.round(x)\n}\n",
	"src/payment/currency.ts": "export const KRW = 'KRW'\n",
	"src/payment/tax.ts":      "import { round } from './round'\nexport const tax = (x: number) => round(x * 0.1)\n",
	"src/payment/fee.ts":      "import { round } from './round'\nexport const fee = (x: number) => round(x * 0.03)\n",
	"src/payment/index.ts":    "export * from './round'\n",
	"src/date/format.ts":      "export const ymd = (d: Date) => d.toISOString()\n",
}

const modules = "[submodule \"src/submodules/utilities\"]\n\tpath = src/submodules/utilities\n\turl = git@example.com:acme/utilities.git\n"

const utilPaths = `{"compilerOptions": {"baseUrl": ".", "paths": {"@utils/*": ["src/submodules/utilities/src/*"]}}}`

var feFiles = map[string]string{
	"package.json":  `{"name": "web", "dependencies": {"vue": "^3", "vue-router": "^4", "axios": "^1"}}`,
	"tsconfig.json": utilPaths,
	".gitmodules":   modules,
	"src/main.ts":   "import router from './router'\nrouter.isReady()\n",
	"src/router.ts": "import { createRouter } from 'vue-router'\nimport PaymentPage from './views/payment/PaymentPage.vue'\n" +
		"export default createRouter({ routes: [{ path: '/payment', component: PaymentPage }] })\n",
	"src/api/payment.ts": "import axios from 'axios'\n" +
		"export const getPayments = () => axios.get('/payments')\n" +
		"export const refund = (id: string) => axios.post(`/payments/${id}/refund`)\n",
	"src/views/payment/PaymentPage.vue": "<template><div/></template>\n<script setup lang=\"ts\">\nimport { getPayments } from '../../api/payment'\n" +
		"import { usePayment } from './usePayment'\nusePayment(getPayments)\n</script>\n",
	"src/views/payment/PaymentList.vue":   "<template><div/></template>\n<script setup lang=\"ts\">\nimport { refund } from '../../api/payment'\nrefund('1')\n</script>\n",
	"src/views/payment/PaymentDetail.vue": "<template><div/></template>\n<script setup lang=\"ts\">\nimport { money } from './format'\nmoney(1)\n</script>\n",
	"src/views/payment/usePayment.ts":     "import { round } from '@utils/payment/round'\nexport function usePayment(f: () => unknown) {\n  return round(Number(f()))\n}\n",
	"src/views/payment/format.ts":         "export const money = (n: number) => n + '원'\n",
	"src/views/receipt/ReceiptPage.vue": "<template><div/></template>\n<script setup lang=\"ts\">\nimport { money } from '../payment/format'\n" +
		"import { usePayment } from '../payment/usePayment'\nusePayment(() => money(1))\n</script>\n",
	"src/views/settings/a.ts": "export const a = 1\n",
	"src/views/settings/b.ts": "import { a } from './a'\nexport const b = a\n",
	"src/views/settings/c.ts": "import { b } from './b'\nexport const c = b\n",
	"src/views/settings/d.ts": "import { c } from './c'\nexport const d = c\n",
	"src/views/settings/e.ts": "import { d } from './d'\nexport const e = d\n",
}

func beModule(name, route, table string) map[string]string {
	dir := "src/modules/" + name + "/"
	return map[string]string{
		dir + "routes.ts": "import { list, refund } from './service'\nexport default async function routes(fastify: any) {\n" +
			"  fastify.get('" + route + "', async () => list())\n" +
			"  fastify.post('" + route + "/:id/refund', async (req: any) => refund(req.params.id))\n}\n",
		dir + "service.ts": "import { " + name + "s } from './schema'\nimport { round } from '@utils/payment/round'\n" +
			"export function list() {\n  return [" + name + "s]\n}\nexport function refund(id: string) {\n  return round(Number(id))\n}\n",
		dir + "schema.ts": "import { pgTable, serial } from 'drizzle-orm/pg-core'\nexport const " + name + "s = pgTable('" + table + "', {\n  id: serial('id'),\n})\n",
		dir + "repo.ts":   "export const repo = {}\n",
		dir + "types.ts":  "export type Id = string\n",
	}
}

func beFiles() map[string]string {
	out := map[string]string{
		"package.json":  `{"name": "api", "dependencies": {"fastify": "^4", "drizzle-orm": "^0.4"}}`,
		"tsconfig.json": utilPaths,
		".gitmodules":   modules,
		"src/app.ts": "import Fastify from 'fastify'\nimport payment from './modules/payment/routes'\nimport reservation from './modules/reservation/routes'\n" +
			"const app = Fastify()\napp.register(payment)\napp.register(reservation)\n",
	}
	for k, v := range beModule("payment", "/payments", "payments") {
		out[k] = v
	}
	for k, v := range beModule("reservation", "/reservations", "reservations") {
		out[k] = v
	}
	return out
}

type fixture struct {
	t                  *testing.T
	db                 *sql.DB
	util, fe, be       string // repository folders
	utilID, feID, beID string // source ids
	now                time.Time
	ctx                context.Context
}

func newRepo(t *testing.T, dir string, files map[string]string, utilHead string) {
	writeFiles(t, dir, files)
	gitRun(t, dir, "init", "-q", "-b", "main")
	gitRun(t, dir, "add", "-A")
	if utilHead != "" {
		gitRun(t, dir, "update-index", "--add", "--cacheinfo", "160000,"+utilHead+",src/submodules/utilities")
	}
	gitRun(t, dir, "commit", "-q", "-m", "init")
}

// newFixture registers utilities, a front end and a back end that use it as
// a submodule, and snapshots, extracts and analyses the history of all three.
func newFixture(t *testing.T) *fixture {
	root := t.TempDir()
	f := &fixture{t: t, util: filepath.Join(root, "utilities"), fe: filepath.Join(root, "web"), be: filepath.Join(root, "api"),
		now: time.Now(), ctx: context.Background()}
	newRepo(t, f.util, utilFiles, "")
	head := gitRun(t, f.util, "rev-parse", "HEAD")
	newRepo(t, f.fe, feFiles, head)
	newRepo(t, f.be, beFiles(), head)
	st, err := store.Open(filepath.Join(root, "ws.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	if err := st.Migrate(f.ctx, wsmigrations.Files); err != nil {
		t.Fatal(err)
	}
	f.db = st.DB()
	ids := make([]string, 3)
	for i, dir := range []string{f.util, f.fe, f.be} {
		src, _, err := git.Register(f.ctx, f.db, "ws", dir)
		if err != nil {
			t.Fatal(err)
		}
		ids[i] = src.ID
	}
	f.utilID, f.feID, f.beID = ids[0], ids[1], ids[2]
	for _, id := range ids {
		f.refresh(id)
	}
	return f
}

// refresh snapshots, extracts and analyses the history of one source.
func (f *fixture) refresh(sourceID string) {
	f.t.Helper()
	res, err := snapshot.Take(f.ctx, f.db, sourceID)
	if err != nil {
		f.t.Fatal(err)
	}
	if _, err := extract.Run(f.ctx, f.db, res.SnapshotID); err != nil {
		f.t.Fatal(err)
	}
	if _, err := history.Run(f.ctx, f.db, sourceID, f.now); err != nil {
		f.t.Fatal(err)
	}
}

func (f *fixture) run() Result {
	f.t.Helper()
	res, err := Run(f.ctx, f.db, "ws", f.now)
	if err != nil {
		f.t.Fatal(err)
	}
	return res
}

func (f *fixture) rows(q string, args ...any) []string {
	f.t.Helper()
	rows, err := f.db.Query(q, args...)
	if err != nil {
		f.t.Fatal(err)
	}
	defer rows.Close()
	cols, _ := rows.Columns()
	var out []string
	for rows.Next() {
		vals := make([]any, len(cols))
		ptrs := make([]any, len(cols))
		for i := range vals {
			ptrs[i] = &vals[i]
		}
		if err := rows.Scan(ptrs...); err != nil {
			f.t.Fatal(err)
		}
		parts := make([]string, len(vals))
		for i, v := range vals {
			parts[i] = fmt.Sprint(v)
		}
		out = append(out, strings.Join(parts, " | "))
	}
	if err := rows.Err(); err != nil {
		f.t.Fatal(err)
	}
	sort.Strings(out)
	return out
}

func equal(t *testing.T, what string, got []string, want ...string) {
	t.Helper()
	sort.Strings(want)
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Errorf("%s:\ngot:\n  %s\nwant:\n  %s", what, strings.Join(got, "\n  "), strings.Join(want, "\n  "))
	}
}

const compRows = `SELECT src.name, c.name, c.kind, c.files, c.rule, COALESCE(a.name, '-') FROM components c
	JOIN sources src ON src.id = c.source_id LEFT JOIN areas a ON a.id = c.area_id`

func TestGraphMonorepo(t *testing.T) {
	f := newFixture(t)
	res := f.run()
	equal(t, "components", f.rows(compRows),
		"api | modules/payment | dir | 5 | dir:src/modules/payment | payment",
		"api | modules/reservation | dir | 5 | dir:src/modules/reservation | -",
		"api | src (직접 파일) | rest | 1 | rest:src | -",
		"utilities | payment | dir | 5 | submodule:utilities dir:src/payment | payment",
		"utilities | src (직접 파일) | rest | 1 | submodule:utilities rest:src (직접 파일 + 작은 폴더 1개 < 5) | -",
		"web | src (직접 파일) | rest | 2 | rest:src | -",
		"web | views/payment | dir | 7 | dir:src/views/payment + dir:src/api (import 2/2) + dir:src/views/receipt (import 2/2) | payment",
		"web | views/settings | dir | 5 | dir:src/views/settings | -",
	)
	equal(t, "areas", f.rows(`SELECT name, rule, confirmed FROM areas`), "payment | token:payment (저장소 3곳, BE 1·FE 1·LIB 1) | 0")
	equal(t, "component edges", f.rows(`SELECT sa.name || '/' || a.name, sb.name || '/' || b.name, e.kind, e.certainty, e.count FROM component_edges e
		JOIN components a ON a.id = e.from_id JOIN components b ON b.id = e.to_id JOIN sources sa ON sa.id = a.source_id JOIN sources sb ON sb.id = b.source_id
		WHERE e.kind IN ('http', 'submodule')`),
		"web/views/payment | api/modules/payment | http | string_match | 2",
		"web/views/payment | utilities/payment | submodule | static | 1",
		"api/modules/payment | utilities/payment | submodule | static | 1",
		"api/modules/reservation | utilities/payment | submodule | static | 1",
	)
	if res.Components != 8 || res.Areas != 1 || res.AreaMembers != 3 || res.Edges != 7 || res.Cards.Created != 8 {
		t.Errorf("result: %+v", res)
	}
	checkCards(t, f)
	checkReads(t, f)
}

// checkCards: one extracted system card per component, with code-grade
// claims on the route, table and HTTP lines.
func checkCards(t *testing.T, f *fixture) {
	t.Helper()
	equal(t, "system cards", f.rows(`SELECT title, origin, COALESCE(area_id IS NOT NULL, 0), (SELECT COUNT(*) FROM claims WHERE card_id = cards.id)
		FROM cards WHERE kind = 'system'`),
		"api/modules/payment | extracted | 1 | 5",
		"api/modules/reservation | extracted | 0 | 4",
		"api/src (직접 파일) | extracted | 0 | 0",
		"utilities/payment | extracted | 1 | 2",
		"utilities/src (직접 파일) | extracted | 0 | 2",
		"web/src (직접 파일) | extracted | 0 | 2",
		"web/views/payment | extracted | 1 | 3",
		"web/views/settings | extracted | 0 | 2",
	)
	equal(t, "payment claims", f.rows(`SELECT cl.text, cl.grade, ev.kind, json_extract(ev.locator_json, '$.path') || ':' || json_extract(ev.locator_json, '$.startLine')
		FROM claims cl JOIN cards c ON c.id = cl.card_id JOIN claim_evidence ce ON ce.claim_id = cl.id JOIN evidence ev ON ev.id = ce.evidence_id
		WHERE c.title = 'api/modules/payment'`),
		"이 컴포넌트는 코드 파일 5개, 라우트 2개, DB 표 1개, HTTP 요청 0개를 가진다. | inferred | code_span | src/modules/payment/routes.ts:3",
		"라우트 `/payments` 를 등록한다 (GET /payments). | code | code_span | src/modules/payment/routes.ts:3",
		"라우트 `/payments/:id/refund` 를 등록한다 (POST /payments/:id/refund). | code | code_span | src/modules/payment/routes.ts:4",
		"DB 표 `payments` 를 정의한다. | code | code_span | src/modules/payment/schema.ts:2",
		"`routes` 를 내보내고 다른 컴포넌트가 쓴다. | code | code_span | src/modules/payment/routes.ts:2",
	)
	equal(t, "question cards", f.rows(`SELECT COUNT(*) FROM cards WHERE kind = 'question'`), "0")
}

func checkReads(t *testing.T, f *fixture) {
	t.Helper()
	ids := map[string]string{}
	for _, r := range f.rows(`SELECT src.name || '/' || c.name || '=' || c.id FROM components c JOIN sources src ON src.id = c.source_id`) {
		k, v, _ := strings.Cut(r, "=")
		ids[k] = v
	}
	v, err := Get(f.ctx, f.db, ids["api/modules/payment"])
	if err != nil {
		t.Fatal(err)
	}
	d := v.Detail
	if v.Area == nil || v.Area.Name != "payment" || v.SystemCardID == "" || d.RouteCount != 2 || len(d.Tables) != 1 || d.Tables[0].Name != "payments" ||
		len(d.People) != 1 || d.People[0].Share != 1 || len(d.DependedBy) != 2 || d.DependedBy[0].Weights["http"] != 2 ||
		d.Entrypoints[0].Name != "GET /payments" || v.Coverage["system"].Cards != 1 || d.Risk.Untested != 5 {
		t.Errorf("payment detail: %+v area %+v", v, v.Area)
	}
	fe, err := Get(f.ctx, f.db, ids["web/views/payment"])
	if err != nil {
		t.Fatal(err)
	}
	if len(fe.Detail.Entrypoints) == 0 || fe.Detail.Entrypoints[0].Name != "GET /payment" || fe.Detail.HTTPCount != 2 {
		t.Errorf("web views/payment detail: %+v", fe.Detail)
	}
	nb, err := Neighbors(f.ctx, f.db, ids["web/views/payment"], 1)
	if err != nil {
		t.Fatal(err)
	}
	if len(nb.Nodes) != 4 || len(nb.Edges) != 4 { // the 3 around views/payment + api payment → utilities
		t.Errorf("neighbours: %d nodes, %d edges: %+v", len(nb.Nodes), len(nb.Edges), nb.Edges)
	}
	m, err := Map(f.ctx, f.db, "area")
	if err != nil {
		t.Fatal(err)
	}
	if len(m.Groups) != 2 || m.Groups[0].Name != "payment" || m.Groups[1].Name != "(No area)" || len(m.Groups[0].Components) != 3 || len(m.Groups[1].Components) != 5 || m.Totals.Components != 8 {
		t.Errorf("area map: %+v", m)
	}
	if _, err := Map(f.ctx, f.db, "x"); err != ErrBadGroup {
		t.Errorf("bad group: %v", err)
	}
	sc, err := Coverage(f.ctx, f.db)
	if err != nil || len(sc.Sources) != 3 || sc.Components != 8 || sc.GraphAt == "" {
		t.Errorf("coverage: %+v %v", sc, err)
	}
}

// A rerun keeps ids, cards and review states; a removed module's card is archived.
func TestGraphIdempotent(t *testing.T) {
	f := newFixture(t)
	f.run()
	before := f.rows(`SELECT id, name, rule FROM components`)
	var claimID string
	if err := f.db.QueryRow(`SELECT cl.id FROM claims cl JOIN cards c ON c.id = cl.card_id WHERE c.title = 'api/modules/payment' AND cl.text LIKE 'DB 표%'`).
		Scan(&claimID); err != nil {
		t.Fatal(err)
	}
	if _, err := cards.Review(f.ctx, f.db, claimID, "confirmed", ""); err != nil {
		t.Fatal(err)
	}
	cardsBefore := f.rows(`SELECT id, title, updated_at FROM cards`)
	res := f.run()
	equal(t, "components after rerun", f.rows(`SELECT id, name, rule FROM components`), before...)
	equal(t, "cards after rerun", f.rows(`SELECT id, title, updated_at FROM cards`), cardsBefore...)
	if c := res.Cards; c.Created != 0 || c.Updated != 0 || c.Kept != 8 || c.Archived != 0 || c.Claims != 0 || c.Removed != 0 {
		t.Errorf("rerun cards: %+v", c)
	}
	equal(t, "evidence rows", f.rows(`SELECT COUNT(*) FROM evidence`), "20")
	// the relation view's materials are stored for this run's data
	equal(t, "erd materials", f.rows(`SELECT variant, json_array_length(body_json, '$.rows') > 0 FROM erd_materials`), "code | 1")

	if err := os.RemoveAll(filepath.Join(f.be, "src/modules/reservation")); err != nil {
		t.Fatal(err)
	}
	writeFiles(t, f.be, map[string]string{"src/app.ts": "import Fastify from 'fastify'\nimport payment from './modules/payment/routes'\n" +
		"const app = Fastify()\napp.register(payment)\n"})
	gitRun(t, f.be, "add", "-A")
	gitRun(t, f.be, "commit", "-q", "-m", "drop reservation")
	f.refresh(f.beID)
	res = f.run()
	if c := res.Cards; c.Archived != 1 || c.Created != 0 || res.Components != 7 {
		t.Errorf("after removal: %+v", res)
	}
	equal(t, "archived", f.rows(`SELECT title FROM cards WHERE archived_at IS NOT NULL`), "api/modules/reservation")
	equal(t, "review kept", f.rows(`SELECT status FROM claims WHERE id = ?`, claimID), "confirmed")
}

// Narrated claims (narrate_outputs.claim_ids), people's claims and body.narrated survive a rerun;
// stale graph sentences are replaced.
func TestGraphKeepsNarration(t *testing.T) {
	f := newFixture(t)
	f.run()
	var cardID, snapID string
	if err := f.db.QueryRow(`SELECT id, json_extract(body_json, '$.component.id') FROM cards WHERE title = 'api/modules/payment'`).Scan(&cardID, &snapID); err != nil {
		t.Fatal(err)
	}
	if err := f.db.QueryRow(`SELECT id FROM snapshots WHERE source_id = ? AND status = 'done' ORDER BY taken_at DESC LIMIT 1`, f.beID).Scan(&snapID); err != nil {
		t.Fatal(err)
	}
	add := func(text string) string {
		ev, err := evidence.CodeSpan(f.ctx, f.db, "ws", snapID, "src/modules/payment/schema.ts", 2, 2, "")
		if err != nil {
			t.Fatal(err)
		}
		if err := evidence.Save(f.ctx, f.db, &ev); err != nil {
			t.Fatal(err)
		}
		c, _, err := cards.AddClaim(f.ctx, f.db, cardID, cards.NewClaim{Text: text, EvidenceIDs: []string{ev.ID}})
		if err != nil {
			t.Fatal(err)
		}
		return c.Claims[len(c.Claims)-1].ID
	}
	narrated := add("`payments` 표에 결제를 저장한다.")
	human := add("결제 표는 `payments` 하나다.")
	stale := add("라우트 `/old` 를 등록한다 (GET /old).")
	if _, err := f.db.Exec(`INSERT INTO narrate_outputs (point, target_id, input_hash, model, state, card_id, claim_ids_json, updated_at)
		VALUES ('L4', ?, 'h', 'm', 'done', ?, json_array(?), 'now')`, cardID, cardID, narrated); err != nil {
		t.Fatal(err)
	}
	if _, err := cards.Review(f.ctx, f.db, narrated, "confirmed", ""); err != nil {
		t.Fatal(err)
	}
	if _, err := f.db.Exec(`UPDATE cards SET body_json = json_set(body_json, '$.narrated', json('{"point":"L4","name":"결제"}'),
		'$.component.rule', 'stale') WHERE id = ?`, cardID); err != nil {
		t.Fatal(err)
	}
	res := f.run()
	if res.Cards.Updated != 1 || res.Cards.Removed != 1 {
		t.Errorf("cards: %+v", res.Cards)
	}
	equal(t, "kept claims", f.rows(`SELECT id, status FROM claims WHERE id IN (?, ?, ?)`, narrated, human, stale),
		narrated+" | confirmed", human+" | unreviewed")
	equal(t, "body", f.rows(`SELECT json_extract(body_json, '$.narrated.name'), json_extract(body_json, '$.component.rule') FROM cards WHERE id = ?`, cardID),
		"결제 | dir:src/modules/payment")
	equal(t, "claims", f.rows(`SELECT COUNT(*) FROM claims WHERE card_id = ?`, cardID), "7")
}

// A card that names the component in its body and also links to it counts once.
func TestCoverageCountsCardOnce(t *testing.T) {
	f := newFixture(t)
	f.run()
	var comp string
	if err := f.db.QueryRow(`SELECT id FROM components WHERE name = 'modules/payment'`).Scan(&comp); err != nil {
		t.Fatal(err)
	}
	body := `{"component":{"id":"` + comp + `"}}`
	both, err := cards.Create(f.ctx, f.db, cards.NewCard{WorkspaceID: "ws", Kind: "policy", Title: "both", Body: json.RawMessage(body), Origin: "human"})
	if err != nil {
		t.Fatal(err)
	}
	linked, err := cards.Create(f.ctx, f.db, cards.NewCard{WorkspaceID: "ws", Kind: "policy", Title: "link only", Origin: "human"})
	if err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{both.Card.ID, linked.Card.ID} {
		if _, err := cards.AddLink(f.ctx, f.db, cards.Link{WorkspaceID: "ws", FromKind: "card", FromID: id, ToKind: "component", ToID: comp,
			Rel: "implements", Method: "human"}); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := f.db.Exec(`UPDATE cards SET status = 'confirmed' WHERE id = ?`, both.Card.ID); err != nil {
		t.Fatal(err)
	}
	v, err := Get(f.ctx, f.db, comp)
	if err != nil {
		t.Fatal(err)
	}
	if got := v.Coverage["policy"]; got.Cards != 2 || got.Confirmed != 1 {
		t.Errorf("policy coverage = %+v, want 2 cards, 1 confirmed", got)
	}
	if got := v.Coverage["system"]; got.Cards != 1 {
		t.Errorf("system coverage = %+v", got)
	}
}

// An English workspace gets English component names, rules and fact
// sentences (the Korean ones stay for a Korean workspace); switching the
// language keeps the ids and replaces the machine sentences.
func TestGraphEnglish(t *testing.T) {
	f := newFixture(t)
	if err := outlang.Save(f.ctx, f.db, outlang.EN); err != nil {
		t.Fatal(err)
	}
	f.run()
	hangul := regexp.MustCompile(`\p{Hangul}`)
	for _, q := range []string{`SELECT name || ' | ' || rule FROM components`, `SELECT name || ' | ' || rule FROM areas`,
		`SELECT title FROM cards WHERE kind = 'system'`, `SELECT cl.text FROM claims cl JOIN cards c ON c.id = cl.card_id WHERE c.kind = 'system'`} {
		for _, r := range f.rows(q) {
			if hangul.MatchString(r) {
				t.Errorf("Korean in an English workspace: %s", r)
			}
		}
	}
	equal(t, "rest names", f.rows(`SELECT name FROM components WHERE kind = 'rest' ORDER BY name LIMIT 1`), "src (own files)")
	equal(t, "payment claims", f.rows(`SELECT cl.text || ' | ' || cl.form FROM claims cl JOIN cards c ON c.id = cl.card_id WHERE c.title = 'api/modules/payment'`),
		"This component has 5 code files, 2 routes, 1 DB tables and 0 HTTP requests. | fact",
		"Registers route `/payments` (GET /payments). | fact",
		"Registers route `/payments/:id/refund` (POST /payments/:id/refund). | fact",
		"Defines DB table `payments`. | fact",
		"Exports `routes`, used by other components. | fact",
	)
	ids := f.rows(`SELECT id FROM components ORDER BY id`)
	cardIDs := f.rows(`SELECT id FROM cards WHERE kind = 'system' AND archived_at IS NULL ORDER BY id`)
	if err := outlang.Save(f.ctx, f.db, outlang.KO); err != nil {
		t.Fatal(err)
	}
	f.run()
	equal(t, "same components", f.rows(`SELECT id FROM components ORDER BY id`), ids...)
	equal(t, "same cards", f.rows(`SELECT id FROM cards WHERE kind = 'system' AND archived_at IS NULL ORDER BY id`), cardIDs...)
	equal(t, "Korean names again", f.rows(`SELECT name FROM components WHERE kind = 'rest' ORDER BY name LIMIT 1`), "src (직접 파일)")
	equal(t, "no English sentence left", f.rows(`SELECT COUNT(*) FROM claims cl JOIN cards c ON c.id = cl.card_id WHERE c.kind = 'system'
		AND (cl.text LIKE 'This component%' OR cl.text LIKE 'Registers route%' OR cl.text LIKE 'Exports %')`), "0")
}
