package prreview

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
)

// The GitHub Action and the workflow example are checked here without
// GitHub: the YAML parses into the expected shape, and the shell steps run
// against fake atlas / gh commands.

const actionDir = "../../.github/actions/atlas-review"

type actionFile struct {
	Name   string `yaml:"name"`
	Inputs map[string]struct {
		Default string `yaml:"default"`
	} `yaml:"inputs"`
	Runs struct {
		Using string `yaml:"using"`
		Steps []step `yaml:"steps"`
	} `yaml:"runs"`
}

type step struct {
	Name string            `yaml:"name"`
	If   string            `yaml:"if"`
	Uses string            `yaml:"uses"`
	Run  string            `yaml:"run"`
	Env  map[string]string `yaml:"env"`
	With map[string]any    `yaml:"with"`
}

type workflow struct {
	On          map[string]any    `yaml:"on"`
	Permissions map[string]string `yaml:"permissions"`
	Jobs        map[string]struct {
		Steps []step `yaml:"steps"`
	} `yaml:"jobs"`
}

func readYAML(t *testing.T, file string, v any) {
	t.Helper()
	raw, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	if err := yaml.Unmarshal(raw, v); err != nil {
		t.Fatalf("%s: %v", file, err)
	}
}

func TestActionYAML(t *testing.T) {
	var a actionFile
	readYAML(t, filepath.Join(actionDir, "action.yml"), &a)
	if a.Runs.Using != "composite" || len(a.Runs.Steps) != 5 {
		t.Fatalf("action: %+v", a.Runs)
	}
	for _, in := range []string{"atlas-version", "lang", "card-titles", "comment", "github-token"} {
		if _, ok := a.Inputs[in]; !ok {
			t.Errorf("input %s missing", in)
		}
	}
	if a.Inputs["lang"].Default != LangEN || a.Inputs["card-titles"].Default != "true" {
		t.Errorf("defaults: %+v", a.Inputs)
	}
	// The release first; Go and a source build only when there is none.
	for _, i := range []int{1, 2} {
		if a.Runs.Steps[i].If != "steps.release.outputs.installed != 'true'" {
			t.Errorf("step %q runs even with a release binary: %q", a.Runs.Steps[i].Name, a.Runs.Steps[i].If)
		}
	}
	review := a.Runs.Steps[3]
	if review.Env["ATLAS_LLM_PROVIDER"] != "none" || review.Env["ATLAS_LLM_CLAUDE_BIN"] != "/usr/bin/false" {
		t.Errorf("review step does not block the AI providers: %+v", review.Env)
	}
	for _, s := range a.Runs.Steps {
		// Expressions go through env, never into the script text (script injection).
		if strings.Contains(s.Run, "${{") {
			t.Errorf("step %q puts an expression into run", s.Name)
		}
		if s.Run != "" {
			script := filepath.Join(actionDir, filepath.Base(strings.Trim(s.Run, `"`)))
			if fi, err := os.Stat(script); err != nil || fi.Mode()&0o111 == 0 {
				t.Errorf("step %q: script %s missing or not executable", s.Name, script)
			}
		}
	}
}

func TestWorkflowExample(t *testing.T) {
	var w workflow
	readYAML(t, "../../docs/examples/atlas-review.yml", &w)
	if _, ok := w.On["pull_request"]; !ok || len(w.On) != 1 {
		t.Errorf("on: %v (pull_request only — pull_request_target would hand a write token to fork code)", w.On)
	}
	want := map[string]string{"contents": "read", "pull-requests": "write"}
	if len(w.Permissions) != len(want) {
		t.Errorf("permissions: %v", w.Permissions)
	}
	for k, v := range want {
		if w.Permissions[k] != v {
			t.Errorf("permissions[%s] = %q, want %q", k, w.Permissions[k], v)
		}
	}
	steps := w.Jobs["review"].Steps
	if len(steps) != 2 || !strings.HasPrefix(steps[0].Uses, "actions/checkout@") || !strings.Contains(steps[1].Uses, "/.github/actions/atlas-review@v") {
		t.Fatalf("steps (the action pinned to a tag, not a branch): %+v", steps)
	}
	if steps[0].With["fetch-depth"] != 0 {
		t.Errorf("checkout must fetch the full history: %v", steps[0].With)
	}
}

// fakeBin writes an executable script into dir.
func fakeBin(t *testing.T, dir, name, body string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(dir, name), []byte("#!/usr/bin/env bash\n"+body), 0o755); err != nil {
		t.Fatal(err)
	}
}

func runScript(t *testing.T, script string, env ...string) (string, error) {
	t.Helper()
	cmd := exec.Command("bash", filepath.Join(actionDir, script))
	cmd.Env = append(os.Environ(), env...)
	out, err := cmd.CombinedOutput()
	return string(out), err
}

func TestReviewScript(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("bash")
	}
	tmp := t.TempDir()
	repo := filepath.Join(tmp, "ws")
	if out, err := exec.Command("git", "init", "-q", repo).CombinedOutput(); err != nil {
		t.Fatal(err, string(out))
	}
	log := filepath.Join(tmp, "atlas.log")
	fakeBin(t, tmp, "atlas", `echo "$* | provider=$ATLAS_LLM_PROVIDER claude=$ATLAS_LLM_CLAUDE_BIN" >> "`+log+`"
case " $* " in *" review-pr "*) echo '`+Marker+`'; echo body ;; esac`)
	out, err := runScript(t, "review.sh", "ATLAS_BIN="+filepath.Join(tmp, "atlas"), "RUNNER_TEMP="+tmp, "GITHUB_WORKSPACE="+repo,
		"GITHUB_OUTPUT="+filepath.Join(tmp, "out"), "GITHUB_STEP_SUMMARY="+filepath.Join(tmp, "summary"),
		"BASE_SHA=b1", "HEAD_SHA=h1", "REVIEW_LANG=en", "CARD_TITLES=false", "MAX_ITEMS=5", "ATLAS_LLM_PROVIDER=anthropic")
	if err != nil {
		t.Fatalf("review.sh: %v\n%s", err, out)
	}
	calls, _ := os.ReadFile(log)
	for _, want := range []string{"init " + repo + " --name pr --no-open", "review-pr pr --base b1 --head h1 --lang en --max 5 --hide-card-titles",
		"provider=none claude=/usr/bin/false"} {
		if !strings.Contains(string(calls), want) {
			t.Errorf("atlas calls lack %q:\n%s", want, calls)
		}
	}
	if o, _ := os.ReadFile(filepath.Join(tmp, "out")); !strings.Contains(string(o), "report="+filepath.Join(tmp, "atlas-review.md")) {
		t.Errorf("output: %s", o)
	}
	if s, _ := os.ReadFile(filepath.Join(tmp, "summary")); !strings.HasPrefix(string(s), Marker) {
		t.Errorf("job summary: %s", s)
	}
}

// TestCommentScript: an existing atlas comment is edited, otherwise one is
// added; a read-only token only warns.
func TestCommentScript(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("bash")
	}
	report := filepath.Join(t.TempDir(), "r.md")
	if err := os.WriteFile(report, []byte(Marker+"\n## atlas\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	cases := map[string]struct {
		existing string // ids the list call prints
		failAll  bool
		want     []string
		out      string
	}{
		"edit":      {existing: "11\n42", want: []string{"--method PATCH repos/o/r/issues/comments/42"}, out: "comment edited: 42"},
		"create":    {want: []string{"--method POST repos/o/r/issues/7/comments"}, out: "comment added"},
		"read-only": {failAll: true, out: "::warning::"},
	}
	for name, c := range cases {
		dir := t.TempDir()
		log := filepath.Join(dir, "gh.log")
		fail := ""
		if c.failAll {
			fail = "[ \"$2\" = --method ] && exit 1\n"
		}
		fakeBin(t, dir, "gh", `echo "$*" >> "`+log+`"
`+fail+`case "$*" in *"--paginate"*) printf '`+strings.ReplaceAll(c.existing, "\n", `\n`)+`' ;; esac`)
		out, err := runScript(t, "comment.sh", "PATH="+dir+":"+os.Getenv("PATH"), "PR_NUMBER=7", "REPORT="+report, "GITHUB_REPOSITORY=o/r")
		if err != nil {
			t.Fatalf("%s: %v\n%s", name, err, out)
		}
		calls, _ := os.ReadFile(log)
		for _, w := range c.want {
			if !strings.Contains(string(calls), w) {
				t.Errorf("%s: gh calls lack %q:\n%s", name, w, calls)
			}
		}
		if !strings.Contains(string(calls), "repos/o/r/issues/7/comments --jq") || !strings.Contains(out, c.out) {
			t.Errorf("%s: %s\n%s", name, out, calls)
		}
	}
	bad := filepath.Join(t.TempDir(), "bad.md")
	_ = os.WriteFile(bad, []byte("no marker\n"), 0o644)
	if out, err := runScript(t, "comment.sh", "PR_NUMBER=7", "REPORT="+bad, "GITHUB_REPOSITORY=o/r"); err == nil {
		t.Errorf("a report without the marker was posted: %s", out)
	}
}

// TestInstallScriptFallsBack: with no release to match (a branch ref, no
// release of a major tag, a failed download) the script says installed=false
// and succeeds, so the source build runs; a version tag is what it downloads.
func TestInstallScriptFallsBack(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("bash")
	}
	cases := map[string]struct {
		env  []string
		list string // what `gh release list` prints
		want string // in the gh calls
	}{
		"branch":          {env: []string{"ACTION_REF=main"}},
		"sha":             {env: []string{"ACTION_REF=0123456789abcdef0123456789abcdef01234567"}},
		"major, none":     {env: []string{"ACTION_REF=v1"}, list: "v0.4.1\n", want: "release list --repo o/atlas"},
		"tag, no asset":   {env: []string{"ACTION_REF=v0.4.1"}, want: "release download v0.4.1 --repo o/atlas --pattern atlas-v0.4.1-linux-"},
		"major, download": {env: []string{"ACTION_REF=v0"}, list: "v0.4.1\nv0.3.0\n", want: "release download v0.4.1 "},
		"input wins":      {env: []string{"ACTION_REF=main", "ATLAS_VERSION=v0.2.0"}, want: "release download v0.2.0 "},
	}
	for name, c := range cases {
		dir := t.TempDir()
		log := filepath.Join(dir, "gh.log")
		fakeBin(t, dir, "gh", `echo "$*" >> "`+log+`"
case "$1 $2" in "release list") printf '`+c.list+`' ;; "release download") exit 1 ;; esac`)
		out := filepath.Join(dir, "out")
		env := append([]string{"PATH=" + dir + ":" + os.Getenv("PATH"), "RUNNER_TEMP=" + dir, "GITHUB_OUTPUT=" + out, "GITHUB_PATH=" + filepath.Join(dir, "path"),
			"ACTION_REPO=o/atlas", "ATLAS_VERSION="}, c.env...)
		if o, err := runScript(t, "install.sh", env...); err != nil {
			t.Fatalf("%s: %v\n%s", name, err, o)
		}
		if got, _ := os.ReadFile(out); string(got) != "installed=false\n" {
			t.Errorf("%s: output %q", name, got)
		}
		calls, _ := os.ReadFile(log)
		if !strings.Contains(string(calls), c.want) || c.want == "" && len(calls) > 0 {
			t.Errorf("%s: gh calls %q, want %q", name, calls, c.want)
		}
	}
}
