package ask

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/forgen-team/atlas/internal/cards"
	"github.com/forgen-team/atlas/internal/connector/git"
	"github.com/forgen-team/atlas/internal/evidence"
	"github.com/forgen-team/atlas/internal/extract"
	"github.com/forgen-team/atlas/internal/snapshot"
	"github.com/forgen-team/atlas/internal/store"
	wsmigrations "github.com/forgen-team/atlas/migrations/workspace"
)

// want is the evidence a question must find: a file (optionally one of its
// symbols) or a card (by title).
type want struct {
	Path   string `json:"path,omitempty"`
	Symbol string `json:"symbol,omitempty"`
	Card   string `json:"card,omitempty"`
}

type regressCase struct {
	Q    string `json:"q"`
	Want want   `json:"want"`
}

// shopCases are ten representative questions over testdata/regress/shop: a
// Korean question about English code, answered through the dictionary,
// compound words, code spellings, a document gloss and a term card.
var shopCases = []regressCase{
	{"환불은 어디서 처리하나?", want{Path: "src/billing/refund.service.ts", Symbol: "refundPayment"}},
	{"쿠폰 할인은 어디서 적용하나", want{Path: "src/billing/coupon.ts", Symbol: "applyCoupon"}},
	{"`cancel_order` 는 어디 있나", want{Path: "src/orders/cancel-order.ts", Symbol: "cancelOrder"}},
	{"팀원 초대는 어디서 하나", want{Path: "src/team/invitations.ts", Symbol: "inviteTeamMember"}},
	{"로그인은 어떻게 동작하나", want{Path: "src/auth/sign-in.ts", Symbol: "signIn"}},
	{"비밀번호재설정 토큰 만료는 어디서 확인하나", want{Path: "src/auth/reset-password.ts", Symbol: "resetPassword"}},
	{"환불 요청 테이블은 어디 있나", want{Path: "db/schema.ts"}},
	{"반품 가능 기간은 며칠인가", want{Path: "src/orders/return-item.ts", Symbol: "returnItem"}},
	{"회원등급은 어떻게 정해지나", want{Path: "src/members/tier.ts", Symbol: "computeTier"}},
	{"환불 한도는 얼마인가", want{Card: "환불 한도"}},
}

// TestRegressShop: each question finds its evidence in the first 5 items of
// the pack, deterministically and without a model (the search step only).
func TestRegressShop(t *testing.T) {
	d := shopWorkspace(t)
	hits5, hits10 := 0, 0
	for _, c := range shopCases {
		p, err := BuildPack(ctx, d, ws, c.Q)
		if err != nil {
			t.Fatal(err)
		}
		rank := wantRank(ctx, d, p, c.Want)
		if rank >= 0 && rank < 5 {
			hits5++
		}
		if rank >= 0 && rank < 10 {
			hits10++
		}
		if rank < 0 || rank >= 5 {
			t.Errorf("%q: want %+v in top 5, rank %d\n%s", c.Q, c.Want, rank, packSummary(p, 8))
		}
		again, err := BuildPack(ctx, d, ws, c.Q)
		if err != nil || again.Hash != p.Hash {
			t.Errorf("%q: pack is not reproducible (%v)", c.Q, err)
		}
	}
	t.Logf("shop: top5 %d/%d · top10 %d/%d", hits5, len(shopCases), hits10, len(shopCases))
}

// wantRank is the index of the first pack item that is the wanted evidence, or -1.
func wantRank(ctx context.Context, d *sql.DB, p Pack, w want) int {
	for i, it := range p.Items {
		l := it.Evidence.Locator
		switch {
		case w.Card != "":
			if it.CardTitle == w.Card {
				return i
			}
		case l.Path == w.Path || strings.HasSuffix(l.Path, "/"+w.Path):
			if w.Symbol == "" || strings.HasSuffix(l.Symbol, "#"+w.Symbol) || strings.Contains(it.Evidence.Quote, w.Symbol) {
				return i
			}
		}
	}
	return -1
}

func packSummary(p Pack, n int) string {
	var b strings.Builder
	fmt.Fprintf(&b, "  concepts:")
	for _, c := range p.Concepts {
		fmt.Fprintf(&b, " %s%v", c.Key, c.Terms)
	}
	for i, it := range p.Items[:min(n, len(p.Items))] {
		fmt.Fprintf(&b, "\n  %d %s %d %s %s %s", i, it.Source, it.Score, it.Evidence.Locator.Path, it.Evidence.Locator.Symbol, it.CardTitle)
	}
	return b.String()
}

// shopWorkspace syncs and extracts testdata/regress/shop as a git source and
// adds a term card (회원등급 → computeTier) and a policy card (환불 한도).
func shopWorkspace(t *testing.T) *sql.DB {
	t.Helper()
	d, snapID := repoWorkspace(t, os.DirFS("testdata/regress/shop"))
	body, _ := json.Marshal(map[string]any{"label": "회원등급", "aliases": []string{"등급"}, "codeIdentifiers": []string{"computeTier"}})
	if _, err := cards.Create(ctx, d, cards.NewCard{WorkspaceID: ws, Kind: "term", Title: "회원등급", Body: body, Origin: "human"}); err != nil {
		t.Fatal(err)
	}
	ev, err := evidence.CodeSpan(ctx, d, ws, snapID, "src/billing/refund.service.ts", 4, 7, "")
	if err != nil {
		t.Fatal(err)
	}
	if err := evidence.Save(ctx, d, &ev); err != nil {
		t.Fatal(err)
	}
	if _, err := cards.Create(ctx, d, cards.NewCard{WorkspaceID: ws, Kind: "policy", Title: "환불 한도", Origin: "human",
		Claims: []cards.NewClaim{{Text: "`refundPayment` 는 결제 금액을 넘는 환불을 막는다.", EvidenceIDs: []string{ev.ID}}}}); err != nil {
		t.Fatal(err)
	}
	return d
}

// repoWorkspace commits files as a git repository, registers it as the
// workspace's source and reads its code; it returns the snapshot too.
func repoWorkspace(t *testing.T, files fs.FS) (*sql.DB, string) {
	t.Helper()
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git is not installed")
	}
	st, err := store.Open(filepath.Join(t.TempDir(), "w.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	if err := st.Migrate(ctx, wsmigrations.Files); err != nil {
		t.Fatal(err)
	}
	d := st.DB()
	repo := filepath.Join(t.TempDir(), "repo")
	if err := os.CopyFS(repo, files); err != nil {
		t.Fatal(err)
	}
	for _, args := range [][]string{{"init", "-q", "-b", "main"}, {"add", "-A"},
		{"-c", "user.name=t", "-c", "user.email=t@example.com", "commit", "-q", "-m", "shop"}} {
		if out, err := exec.Command("git", append([]string{"-C", repo}, args...)...).CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	src, _, err := git.Register(ctx, d, ws, repo)
	if err != nil {
		t.Fatal(err)
	}
	snap, err := snapshot.Take(ctx, d, src.ID)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := extract.Run(ctx, d, snap.SnapshotID); err != nil {
		t.Fatal(err)
	}
	return d, snap.SnapshotID
}

// TestRegressFile measures a question set on a workspace database copy —
// the demo workspace (testdata/regress/demo.json, public repositories of
// demo/) or a private one whose questions stay outside the repository:
//
//	ATLAS_REGRESS_DB=<workspace .db> ATLAS_REGRESS_CASES=<cases .json> go test -run TestRegressFile -v ./internal/ask
//
// It prints each question's rank and the top-5 / top-10 hits; it fails nothing.
func TestRegressFile(t *testing.T) {
	path, file := os.Getenv("ATLAS_REGRESS_DB"), os.Getenv("ATLAS_REGRESS_CASES")
	if path == "" || file == "" {
		t.Skip("set ATLAS_REGRESS_DB and ATLAS_REGRESS_CASES")
	}
	raw, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	var cases []regressCase
	if err := json.Unmarshal(raw, &cases); err != nil {
		t.Fatal(err)
	}
	st, err := store.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	if err := st.Migrate(ctx, wsmigrations.Files); err != nil {
		t.Fatal(err)
	}
	d := st.DB()
	var wsID string
	if err := d.QueryRow(`SELECT workspace_id FROM sources ORDER BY id LIMIT 1`).Scan(&wsID); err != nil {
		t.Fatal(err)
	}
	hits5, hits10 := 0, 0
	for i, c := range cases {
		p, err := BuildPack(ctx, d, wsID, c.Q)
		if err != nil {
			t.Fatal(err)
		}
		rank := wantRank(ctx, d, p, c.Want)
		if rank >= 0 && rank < 5 {
			hits5++
		}
		if rank >= 0 && rank < 10 {
			hits10++
		}
		line := fmt.Sprintf("%2d rank %3d items %2d", i+1, rank, len(p.Items))
		if os.Getenv("ATLAS_REGRESS_QUIET") == "" { // the questions of a private set stay off the log
			line += " " + c.Q + "\n" + packSummary(p, 5)
		}
		t.Log(line)
	}
	t.Logf("top5 %d/%d · top10 %d/%d", hits5, len(cases), hits10, len(cases))
}
