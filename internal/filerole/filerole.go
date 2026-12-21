// Package filerole sorts repository files and repositories by what they are
// for (DESIGN §12.1 "노이즈 빼기"): a file is code, test, generated, config or
// doc (Of, by path only — the same rule everywhere); a repository is code,
// doc or config (RepoOf, by the share of its files). Test and generated
// files, every file of a doc or config repository and the workspace's own
// excluded paths are noise: the map, flows, impact and question packs leave
// them out unless asked (Filter, IncludeNoise). Nothing is deleted.
package filerole

import (
	"path"
	"strings"
)

// Version changes whenever a rule of Of changes (files.role is recomputed, see Sync).
const Version = "1"

// File roles (files.role).
const (
	Code      = "code"
	Test      = "test"      // tests, mocks, fixtures, stories, test data
	Generated = "generated" // generated types and clients, lock files, migration snapshots, vendored code
	Config    = "config"    // build, lint, CI and package settings
	Doc       = "doc"       // prose: markdown, docs folders
)

// Roles lists the file roles in display order.
var Roles = []string{Code, Test, Generated, Config, Doc}

// testDirs are folders holding tests, mocks, fixtures and stories.
var testDirs = set("__tests__", "__mocks__", "__fixtures__", "__snapshots__", "test", "tests", "e2e", "fixture", "fixtures",
	"mock", "mocks", "testdata", "test-data", "storybook", ".storybook", "stories", "cypress", "playwright",
	"test-utils", "test_utils", "testutils", "testutil", "test-helpers", "test_helpers")

// testInfixes mark a test file by name: foo.spec.ts, foo.test.ts, Foo.stories.tsx, foo.mock.ts …
var testInfixes = []string{".test.", ".spec.", ".stories.", ".story.", ".mock.", ".mocks.", ".fixture.", ".fixtures.", ".e2e.", ".cy."}

// testNames are test setup files.
var testNames = set("setuptests.ts", "setuptests.js", "jest.setup.js", "jest.setup.ts", "vitest.setup.ts", "vitest.setup.js", "conftest.py")

// generatedDirs hold generated or vendored code.
var generatedDirs = set("__generated__", "generated", ".generated", "vendor", "third_party", "third-party")

// generatedInfixes mark generated files by name: foo.gen.ts, foo.generated.ts, foo.pb.go …
var generatedInfixes = []string{".gen.", ".generated.", ".pb.", "_pb2."}

// generatedNames are lock files and files written by build plugins.
var generatedNames = set("package-lock.json", "npm-shrinkwrap.json", "yarn.lock", "pnpm-lock.yaml", "bun.lockb", "go.sum",
	"cargo.lock", "gemfile.lock", "poetry.lock", "composer.lock", "pipfile.lock", "auto-imports.d.ts", "components.d.ts", "typed-router.d.ts")

// configNames are package, build, lint and CI settings files.
var configNames = set("package.json", "tsconfig.json", "jsconfig.json", ".editorconfig", ".gitignore", ".gitattributes", ".npmrc", ".nvmrc",
	".prettierrc", ".prettierignore", ".eslintrc", ".eslintignore", ".babelrc", ".browserslistrc", ".dockerignore", "dockerfile",
	"makefile", "go.mod", "turbo.json", "nx.json", "lerna.json", "renovate.json", ".env.example", "bitbucket-pipelines.yml", "netlify.toml", "vercel.json")

// configDirs hold CI and editor settings.
var configDirs = set(".github", ".circleci", ".husky", ".vscode", ".idea", ".devcontainer", ".gitlab")

// configExts are settings formats (a YAML or TOML file is settings unless a rule above said otherwise).
var configExts = set(".yml", ".yaml", ".toml", ".ini", ".properties", ".cfg", ".conf")

// docExts are prose formats.
var docExts = set(".md", ".mdx", ".markdown", ".rst", ".adoc", ".txt")

// docDirs hold documentation.
var docDirs = set("docs", "doc", "documentation", "wiki", "adr", "adrs", "rfcs")

// Of is the role of a repository path (slash separated), by path alone.
// Test wins over generated, generated over config and doc.
func Of(p string) string {
	parts := strings.Split(strings.Trim(p, "/"), "/")
	dirs, base := parts[:len(parts)-1], strings.ToLower(parts[len(parts)-1])
	inDir := func(names map[string]bool) bool {
		for _, d := range dirs {
			if names[strings.ToLower(d)] {
				return true
			}
		}
		return false
	}
	switch {
	case isTestName(base) || inDir(testDirs) || testSuffixDir(dirs):
		return Test
	case isGeneratedName(base) || inDir(generatedDirs) || migrationSnapshot(dirs, base):
		return Generated
	}
	ext := path.Ext(base)
	switch {
	case docExts[ext] || isDocName(base):
		return Doc
	case configNames[base] || inDir(configDirs) || configExts[ext] || isConfigName(base):
		return Config
	case inDir(docDirs):
		return Doc
	}
	return Code
}

// dictDirs hold UI text dictionaries (문구 사전): translations, locale files.
var dictDirs = set("i18n", "l10n", "locale", "locales", "lang", "langs", "translations", "translation", "dict", "dicts", "dictionary", "dictionaries")

// IsDictionary reports whether p is a UI text dictionary (문구 사전) by its
// folder: one big object of screen strings, code by role but hardly ever what
// a question about behaviour is about.
func IsDictionary(p string) bool {
	parts := strings.Split(strings.Trim(p, "/"), "/")
	for _, d := range parts[:len(parts)-1] {
		if dictDirs[strings.ToLower(d)] {
			return true
		}
	}
	return false
}

// Noise reports whether a file role is left out of code views by default.
func Noise(role string) bool { return role == Test || role == Generated }

// IsTest reports a test-role file (tests, mocks, fixtures, stories, test
// data): the one test rule of every package that skips or marks tests.
func IsTest(p string) bool { return Of(p) == Test }

// testSupportDirs hold files with the test role that are not tests
// themselves (mocks, fixtures, stories, snapshots, test data).
var testSupportDirs = set("__mocks__", "__fixtures__", "__snapshots__", "fixture", "fixtures", "mock", "mocks",
	"testdata", "test-data", "storybook", ".storybook", "stories")

// testSupportInfixes mark the same by name.
var testSupportInfixes = []string{".stories.", ".story.", ".mock.", ".mocks.", ".fixture.", ".fixtures."}

// IsTestCode reports a test a runner runs (foo.spec.ts, foo_test.go,
// __tests__/…, e2e/…): an IsTest file that is not a mock, fixture, story or
// snapshot. For "is this code tested" questions, where a story or a mock
// next to a file does not cover it.
func IsTestCode(p string) bool {
	if !IsTest(p) {
		return false
	}
	parts := strings.Split(strings.Trim(p, "/"), "/")
	base := strings.ToLower(parts[len(parts)-1])
	if strings.HasSuffix(base, ".snap") {
		return false
	}
	for _, s := range testSupportInfixes {
		if strings.Contains(base, s) {
			return false
		}
	}
	for _, d := range parts[:len(parts)-1] {
		if testSupportDirs[strings.ToLower(d)] {
			return false
		}
	}
	return true
}

func isTestName(base string) bool {
	if testNames[base] || strings.HasSuffix(base, "_test.go") || strings.HasSuffix(base, "_test.py") ||
		(strings.HasPrefix(base, "test_") && strings.HasSuffix(base, ".py")) || strings.HasSuffix(base, ".snap") {
		return true
	}
	for _, s := range testInfixes {
		if strings.Contains(base, s) {
			return true
		}
	}
	return false
}

// testSuffixDir: integration-tests/, e2e_tests/, api-test/ …
func testSuffixDir(dirs []string) bool {
	for _, d := range dirs {
		d = strings.ToLower(d)
		for _, s := range []string{"-tests", "_tests", "-test", "_test", "-test-utils", "_test_utils"} {
			if strings.HasSuffix(d, s) {
				return true
			}
		}
	}
	return false
}

func isGeneratedName(base string) bool {
	if generatedNames[base] || strings.HasSuffix(base, ".lock") {
		return true
	}
	for _, s := range generatedInfixes {
		if strings.Contains(base, s) {
			return true
		}
	}
	return false
}

// migrationSnapshot: schema snapshots a migration tool writes next to the
// migrations (drizzle migrations/meta/0001_snapshot.json, _journal.json).
func migrationSnapshot(dirs []string, base string) bool {
	if len(dirs) == 0 || strings.ToLower(dirs[len(dirs)-1]) != "meta" || !strings.HasSuffix(base, ".json") {
		return false
	}
	for _, d := range dirs {
		if strings.Contains(strings.ToLower(d), "migration") {
			return true
		}
	}
	return false
}

func isDocName(base string) bool {
	for _, n := range []string{"readme", "changelog", "license", "licence", "contributing", "authors", "notice"} {
		if base == n || strings.HasPrefix(base, n+".") {
			return true
		}
	}
	return false
}

// isConfigName: vite.config.ts, jest.config.js, .eslintrc.cjs, tsconfig.app.json, Dockerfile.dev …
func isConfigName(base string) bool {
	switch {
	case strings.Contains(base, ".config."), strings.HasPrefix(base, ".eslintrc"), strings.HasPrefix(base, ".prettierrc"),
		strings.HasPrefix(base, ".babelrc"), strings.HasPrefix(base, ".stylelintrc"), strings.HasPrefix(base, "tsconfig.") && strings.HasSuffix(base, ".json"),
		strings.HasPrefix(base, "dockerfile."), strings.HasPrefix(base, "docker-compose"):
		return true
	}
	return false
}

func set(items ...string) map[string]bool {
	m := make(map[string]bool, len(items))
	for _, it := range items {
		m[it] = true
	}
	return m
}

// Rule describes one built-in rule for the settings screen.
type Rule struct {
	Role     string   `json:"role"`
	Noise    bool     `json:"noise"` // left out of code views by default
	Examples []string `json:"examples"`
}

// Rules are the built-in rules in words (what Of checks), for the settings screen.
var Rules = []Rule{
	{Test, true, []string{"*.test.*", "*.spec.*", "*.stories.*", "*_test.go", "__tests__/", "__mocks__/", "test/", "tests/", "e2e/", "fixtures/", "mocks/", "storybook/", "*-tests/"}},
	{Generated, true, []string{"*.gen.*", "*.generated.*", "*.pb.*", "generated/", "vendor/", "package-lock.json", "yarn.lock", "pnpm-lock.yaml", "*.lock", "migrations/**/meta/*.json"}},
	{Config, false, []string{"package.json", "tsconfig*.json", "*.config.*", ".eslintrc*", "Dockerfile", "*.yml", ".github/"}},
	{Doc, false, []string{"*.md", "*.mdx", "*.rst", "*.txt", "README*", "docs/"}},
}
