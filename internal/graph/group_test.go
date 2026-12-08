package graph

import (
	"fmt"
	"slices"
	"strings"
	"testing"
)

func files(paths ...string) []srcFile {
	out := make([]srcFile, len(paths))
	for i, p := range paths {
		out[i] = srcFile{id: int64(i + 1), path: p, lines: 10}
	}
	return out
}

func many(dir string, n int) []string {
	out := make([]string, n)
	for i := range out {
		out[i] = fmt.Sprintf("%s/f%03d.ts", dir, i)
	}
	return out
}

func summary(gs []*group, in sourceInput) []string {
	var out []string
	for _, g := range gs {
		out = append(out, fmt.Sprintf("%s %s %d", g.kind, g.rule, len(g.files)))
	}
	slices.Sort(out)
	return out
}

// A folder over MaxFiles is split into its subfolders; flat route folders split by route prefix.
func TestGroupSplitAndRoutes(t *testing.T) {
	var paths []string
	paths = append(paths, many("src/features/crm/cart", 150)...)
	paths = append(paths, many("src/features/crm/message", 100)...)
	paths = append(paths, many("src/features/crm/tiny", 2)...)
	paths = append(paths, "src/features/crm/index.ts")
	paths = append(paths, "src/routes/payments.ts", "src/routes/payment-items.ts", "src/routes/claims.ts", "src/routes/util.ts", "src/routes/index.ts")
	paths = append(paths, "src/submodules/utilities/a.ts")
	in := sourceInput{id: "s", name: "be", files: files(paths...), submodules: []string{"src/submodules/utilities"},
		routes: map[string][]string{
			"src/routes/payments.ts":      {"/api/v1/payments", "/api/v1/payments/:id"},
			"src/routes/payment-items.ts": {"/payments/:id/items"},
			"src/routes/claims.ts":        {"/claims"},
		}}
	got := summary(groupSource(in), in)
	want := []string{
		"dir dir:src/features/crm (파일 253개 > 200: 하위 폴더 3개로 나눔) 3",
		"dir dir:src/features/crm/cart 150",
		"dir dir:src/features/crm/message 100",
		"dir dir:src/routes 2",
		"route route:/claims (src/routes) 1",
		"route route:/payments (src/routes) 2",
		"submodule submodule:src/submodules/utilities 1",
	}
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Errorf("groups:\n  %s", strings.Join(got, "\n  "))
	}
}

func TestPathTokens(t *testing.T) {
	cases := map[string][]string{
		"deskVisitTable":       {"desk", "visit"},
		"ocsV2Order":           {"ocs", "order"},
		"payment-items":        {"payment"},
		"결제관리":                 {"결제관리"},
		"reservations_history": {"reservation", "history"},
		"components":           nil,
		"apis":                 nil,
		"canvas":               {"canvas"},
		"nonBenefitPackage":    {"benefit", "package"},
	}
	for in, want := range cases {
		if got := pathTokens([]string{in}); !slices.Equal(got, want) {
			t.Errorf("pathTokens(%q) = %v, want %v", in, got, want)
		}
	}
}
