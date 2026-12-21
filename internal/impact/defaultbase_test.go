package impact

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/forgen-team/atlas/internal/i18n"
)

// branchOff adds a branch from main in the gitRepo folder with the given
// files written (path → content) and committed.
func branchOff(t *testing.T, dir, branch string, files map[string]string) {
	t.Helper()
	g := func(args ...string) {
		t.Helper()
		cmd := exec.Command("git", append([]string{"-C", dir, "-c", "user.name=t", "-c", "user.email=t@example.com"}, args...)...)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	g("checkout", "-q", "-b", branch, "main")
	for p, content := range files {
		full := filepath.Join(dir, p)
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	g("add", ".")
	g("commit", "-q", "-m", branch)
}

// TestDiffDefaultBaseAndSourceName: an empty base is the repository's
// default branch (no "develop" guess), and every label names the git source
// instead of its id — queued, done and listed.
func TestDiffDefaultBaseAndSourceName(t *testing.T) {
	dir, _ := gitRepo(t)
	db := fixture(t, dir)
	list, def, err := Branches(ctx, db, srcBE, 0)
	if err != nil || def != "main" || len(list) < 2 {
		t.Fatalf("branches = %v %q %v", list, def, err)
	}
	r, err := Create(ctx, db, wsID, Input{Kind: KindDiff, Source: srcBE, Head: "feature", NoLLM: true})
	if err != nil {
		t.Fatal(err)
	}
	const want = "shop-backend main…feature"
	if r.Input.Base != "main" || r.Label != want {
		t.Fatalf("created = base %q label %q", r.Input.Base, r.Label)
	}
	done, err := Execute(ctx, db, nil, r.ID)
	if err != nil || done.State != StateDone {
		t.Fatalf("execute = %+v %v", done, err)
	}
	if done.Label != want {
		t.Errorf("done label = %q", done.Label)
	}
	runs, err := List(ctx, db, 10)
	if err != nil || len(runs) != 1 || runs[0].Label != want {
		t.Errorf("listed = %+v %v", runs, err)
	}

	// A base left empty on a source this server cannot read (a stored run)
	// is resolved by the analysis itself.
	g, err := Analyze(ctx, db, Input{Kind: KindDiff, Source: "shop-backend", Head: "feature"})
	if err != nil || g.Diff == nil || g.Diff.Base != "main" {
		t.Fatalf("analyze without base = %+v %v", g.Diff, err)
	}
	if got := (Input{Kind: KindDiff, Source: srcBE, Head: "feature"}).LabelIn(map[string]string{srcBE: "shop-backend"}); got != "shop-backend "+i18n.T("srv.impact.label.default_base")+"…feature" {
		t.Errorf("label without base = %q", got)
	}
}

// TestDocsOnlyDiffIsNoCodeChange: a branch that changed only docs, settings
// or images finishes with "no code change" and its file counts by role — not
// as a failed run; a branch with an unread code file still fails.
func TestDocsOnlyDiffIsNoCodeChange(t *testing.T) {
	dir, _ := gitRepo(t)
	db := fixture(t, dir)
	branchOff(t, dir, "docs", map[string]string{"README.md": "# shop\n", "docs/guide.md": "guide\n", "tsconfig.json": "{}\n", "public/logo.png": "png"})
	r, err := Create(ctx, db, wsID, Input{Kind: KindDiff, Source: srcBE, Base: "main", Head: "docs", NoLLM: true})
	if err != nil {
		t.Fatal(err)
	}
	done, err := Execute(ctx, db, nil, r.ID)
	if err != nil || done.State != StateDone || done.Graph == nil {
		t.Fatalf("docs-only run = %+v %v", done, err)
	}
	nc := done.Graph.NoCodeChange
	if nc == nil || nc.Files != 4 || nc.Roles["doc"] != 2 || nc.Roles["config"] != 1 || nc.Roles["asset"] != 1 {
		t.Fatalf("no code change = %+v", nc)
	}
	if len(done.Graph.Seeds) != 0 || done.Graph.Nodes == nil || done.Graph.Ranked == nil || done.Label != "shop-backend main…docs" {
		t.Errorf("empty result = seeds %v nodes %v ranked %v label %q", done.Graph.Seeds, done.Graph.Nodes, done.Graph.Ranked, done.Label)
	}

	if md := Markdown(done); !strings.Contains(md, i18n.T("srv.impact.md.no_code", 4, i18n.T("srv.impact.role.doc")+" 2 · "+i18n.T("srv.impact.role.config")+" 1 · "+i18n.T("srv.impact.role.asset")+" 1")) ||
		!strings.Contains(md, "`docs/guide.md`") {
		t.Errorf("markdown = %s", md)
	}

	branchOff(t, dir, "gocode", map[string]string{"cmd/main.go": "package main\n"})
	// a code file the index does not know: not a failure — a result that says the changed code is unread
	g, err := Analyze(ctx, db, Input{Kind: KindDiff, Source: srcBE, Base: "main", Head: "gocode"})
	if err != nil || g.NoCodeChange == nil || g.NoCodeChange.Unread != 1 || g.NoCodeChange.Roles["code"] != 1 {
		t.Errorf("unread code = %+v %v", g.NoCodeChange, err)
	}
}

// TestDataAndSubmoduleDiffIsNoCodeChange: a branch that adds data files
// with Korean names and moves a submodule pointer (the ERP hotfix/2027-수가
// shape) is "no code change" counted as data and submodule — the paths stay
// readable (no "\354…" quoting) and none of them is taken for unread code.
func TestDataAndSubmoduleDiffIsNoCodeChange(t *testing.T) {
	dir, _ := gitRepo(t)
	db := fixture(t, dir)
	const fee = "scripts/reference-fee/수가_2027.json"
	branchOff(t, dir, "fee", map[string]string{fee: "[]\n", "scripts/reference-fee/수가_2027.csv": "a,b\n"})
	g := func(args ...string) string {
		t.Helper()
		out, err := exec.Command("git", append([]string{"-C", dir, "-c", "user.name=t", "-c", "user.email=t@example.com"}, args...)...).CombinedOutput()
		if err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
		return strings.TrimSpace(string(out))
	}
	g("update-index", "--add", "--cacheinfo", "160000,"+g("rev-parse", "main")+",src/submodules/utilities")
	g("commit", "-q", "-m", "pointer")

	gr, err := Analyze(ctx, db, Input{Kind: KindDiff, Source: srcBE, Base: "main", Head: "fee"})
	if err != nil {
		t.Fatal(err)
	}
	nc := gr.NoCodeChange
	if nc == nil || nc.Unread != 0 || nc.Files != 3 || nc.Roles["data"] != 2 || nc.Roles["submodule"] != 1 {
		t.Fatalf("no code change = %+v", nc)
	}
	paths := map[string]bool{}
	for _, f := range gr.Diff.Files {
		paths[f.Path] = true
	}
	if !paths[fee] || !paths["src/submodules/utilities"] {
		t.Errorf("diff paths = %v", paths)
	}
	r, err := Create(ctx, db, wsID, Input{Kind: KindDiff, Source: srcBE, Base: "main", Head: "fee", NoLLM: true})
	if err != nil {
		t.Fatal(err)
	}
	done, err := Execute(ctx, db, nil, r.ID)
	if err != nil {
		t.Fatal(err)
	}
	if md := Markdown(done); !strings.Contains(md, i18n.T("srv.impact.role.data")+" 2 · "+i18n.T("srv.impact.role.submodule")+" 1") || !strings.Contains(md, "`"+fee+"`") {
		t.Errorf("markdown = %s", md)
	}
}
