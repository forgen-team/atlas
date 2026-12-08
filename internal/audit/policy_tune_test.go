package audit

import (
	"fmt"
	"os"
	"sort"
	"strconv"
	"strings"
	"testing"

	"github.com/forgen-team/atlas/internal/policy"
	"github.com/forgen-team/atlas/internal/store"
	wsmigrations "github.com/forgen-team/atlas/migrations/workspace"
)

// TestPolicyTune breaks the policy support metric (policySupport, unchanged)
// of a real workspace down: for the top N live candidates, the share backed
// by an outside item, by the kind of the candidate's lead signal, by each
// signal kind it has, and by what backed it (a document-check match kind
// or the harness's own probe). ATLAS_TUNE_POLICY=1 re-runs the policy pass
// first (on the copy).
//
//	ATLAS_TUNE_DB=<workspace .db copy> ATLAS_TUNE_WS=<id> [ATLAS_TUNE_TOP=200] [ATLAS_TUNE_OUT=<tsv>] \
//	  go test -run TestPolicyTune -v ./internal/audit
func TestPolicyTune(t *testing.T) {
	path, wsID := os.Getenv("ATLAS_TUNE_DB"), os.Getenv("ATLAS_TUNE_WS")
	if path == "" || wsID == "" {
		t.Skip("set ATLAS_TUNE_DB (workspace database copy) and ATLAS_TUNE_WS")
	}
	st, err := store.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	if err := st.Migrate(ctx, wsmigrations.Files); err != nil {
		t.Fatal(err)
	}
	db := st.DB()
	if os.Getenv("ATLAS_TUNE_POLICY") == "1" {
		res, err := policy.Run(ctx, db, wsID, policy.Options{})
		if err != nil {
			t.Fatal(err)
		}
		t.Logf("policy run: candidates %d · signals %v", res.Candidates, res.Signals)
	}
	for _, top := range []int{50, 100, 200} {
		m := policySupport(ctx, &env{db: db, workspaceID: wsID, p: Params{PolicyTop: top}.WithDefaults()})
		t.Logf("top %d: %s", top, m.Display)
	}
	n := 200
	if raw := os.Getenv("ATLAS_TUNE_TOP"); raw != "" {
		if n, err = strconv.Atoi(raw); err != nil {
			t.Fatal(err)
		}
	}
	m := policySupport(ctx, &env{db: db, workspaceID: wsID, p: Params{PolicyTop: n}.WithDefaults()})
	cands, err := policy.List(ctx, db, wsID, policy.Filter{Kind: policy.KindPolicy, Limit: n})
	if err != nil {
		t.Fatal(err)
	}
	samples, ok := m.Sample.([]policySample)
	if !ok || len(samples) != len(cands) {
		t.Fatalf("samples %T, candidates %d", m.Sample, len(cands))
	}
	byLead, byHas, byBacker := tally{}, tally{}, map[string]int{}
	var out strings.Builder
	for i, c := range cands {
		s := samples[i]
		backed := s.Outside != ""
		byLead.add(leadKind(c), backed)
		seen := map[string]bool{}
		for _, sig := range c.Signals {
			if !seen[sig.Kind] {
				seen[sig.Kind] = true
				byHas.add(sig.Kind, backed)
			}
		}
		if backed {
			byBacker[backerOf(c, s.Outside)]++
		}
		fmt.Fprintf(&out, "%d\t%.2f\t%s\t%v\t%s\t%s\t%s\n", i+1, c.Score, leadKind(c), backed, s.Outside, c.Source+" "+c.Path, c.Title)
	}
	t.Logf("top %d: %s · backed through %v", n, m.Display, byBacker)
	byLead.log(t, "lead")
	byHas.log(t, "has")
	if p := os.Getenv("ATLAS_TUNE_OUT"); p != "" {
		if err := os.WriteFile(p, []byte(out.String()), 0o644); err != nil {
			t.Fatal(err)
		}
	}
}

type tally map[string]*[2]int

func (y tally) add(k string, backed bool) {
	if y[k] == nil {
		y[k] = &[2]int{}
	}
	y[k][0]++
	if backed {
		y[k][1]++
	}
}

func (y tally) log(t *testing.T, name string) {
	keys := make([]string, 0, len(y))
	for k := range y {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		t.Logf("%-4s %-11s 후보 %4d 뒷받침 %4d (%s)", name, k, y[k][0], y[k][1], pct(float64(y[k][1])/float64(y[k][0])))
	}
}

// leadKind is the kind of the candidate's highest-weight signal.
func leadKind(c policy.Candidate) string {
	order := map[string]int{policy.SigCondition: 8, policy.SigPermission: 7, policy.SigMessage: 6, policy.SigTransition: 5,
		policy.SigDateTime: 4, policy.SigSchema: 3, policy.SigConstant: 2, policy.SigTest: 1}
	best := ""
	for _, s := range c.Signals {
		if order[s.Kind] > order[best] {
			best = s.Kind
		}
	}
	return best
}

// backerOf: "docs:<match kind>" when the policy pass's document check found
// the outside item, else "probe:<where the probe comes from>".
func backerOf(c policy.Candidate, outside string) string {
	kind, p, _ := strings.Cut(outside, ": ")
	for _, d := range c.Docs.Matches {
		if d.Probe == p && strings.HasPrefix(d.Where, kind+":") {
			return "docs:" + d.Kind
		}
	}
	if c.Symbol != "" && lastName(c.Symbol) == p {
		return "probe:symbol"
	}
	for _, s := range c.Signals {
		switch {
		case strings.Contains(s.Message, p):
			return "probe:" + s.Kind + ".message"
		case s.Name == p:
			return "probe:" + s.Kind + ".name"
		case strings.Contains(s.To+" "+s.Value+" "+strings.Join(s.Parts, " "), p):
			return "probe:" + s.Kind + ".value"
		}
	}
	return "probe:other"
}
