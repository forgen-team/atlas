package audit

import (
	"encoding/json"
	"hash/fnv"
	"os"
	"strings"
	"sync"
	"testing"

	"github.com/forgen-team/atlas/internal/filerole"
	"github.com/forgen-team/atlas/internal/impact"
	"github.com/forgen-team/atlas/internal/store"
	wsmigrations "github.com/forgen-team/atlas/migrations/workspace"
)

// TestTuneSplit measures recall@10/@20 of impact.Rank on every qualifying
// merged PR of a real workspace, split in two by a fixed seed: change the
// rank weights while watching "tune", decide on "check" (DESIGN §12.1).
//
//	ATLAS_TUNE_DB=<workspace .db> go test -run TestTuneSplit -v -timeout 30m ./internal/audit
func TestTuneSplit(t *testing.T) {
	path := os.Getenv("ATLAS_TUNE_DB")
	if path == "" {
		t.Skip("set ATLAS_TUNE_DB to a workspace database copy")
	}
	if raw := os.Getenv("ATLAS_TUNE_TRIM"); raw != "" {
		old := impact.Trim
		if err := json.Unmarshal([]byte(raw), &impact.Trim); err != nil {
			t.Fatal(err)
		}
		defer func() { impact.Trim = old }()
		t.Logf("trim %+v", impact.Trim)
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
	idx, err := loadPRs(ctx, db, execGit{})
	if err != nil {
		t.Fatal(err)
	}
	indexed, err := indexedFiles(ctx, db, true)
	if err != nil {
		t.Fatal(err)
	}
	// ATLAS_TUNE_NOISE=1 keeps tests, generated files and doc repositories
	// in the result (the behaviour before DESIGN §12.1 "노이즈 빼기").
	includeNoise := os.Getenv("ATLAS_TUNE_NOISE") == "1"
	nf, err := filerole.LoadFilter(ctx, db)
	if err != nil {
		t.Fatal(err)
	}
	p := Params{}.WithDefaults()
	// Co-change as of each PR's merge (ImpactVersion 2 and later); ATLAS_TUNE_LEAKY=1
	// reads the couplings table instead (version 1: the PR and later commits leak in).
	leaky := os.Getenv("ATLAS_TUNE_LEAKY") == "1"
	co := newCochange(db)
	var mu sync.Mutex
	var wg sync.WaitGroup
	sem := make(chan struct{}, 8)
	var others, at10, at20, shown, hits, top10, top20 [2]int
	var cOthers, cAt20, cHits [2]int // code files only (truth without noise)
	var noiseShown [2]int            // shown files that are noise
	var sizes [2][]int
	for _, pr := range idx.linked {
		if len(pr.files) < p.PRFilesMin || len(pr.files) > p.PRFilesMax {
			continue
		}
		var in []FileChange
		for _, f := range pr.files {
			if indexed[pr.sourceID][f.Path] {
				in = append(in, f)
			}
		}
		if len(in) < 2 {
			continue
		}
		wg.Add(1)
		go func() {
			defer wg.Done()
			sem <- struct{}{}
			defer func() { <-sem }()
			seed := seedFile(in)
			var asOf impact.CouplingLookup
			if !leaky {
				var err error
				if asOf, err = co.asOf(ctx, execGit{}, pr); err != nil {
					t.Error(err)
					return
				}
			}
			g, err := impact.Analyze(ctx, db, impact.Input{Kind: impact.KindSymbols, Targets: []string{pr.sourceID + ":" + seed}, NoLLM: true, IncludeNoise: includeNoise, Couplings: asOf})
			if err != nil {
				return
			}
			rank := map[string]int{}
			ranked := impact.Rank(g)
			for i, r := range ranked {
				rank[r.Source+"\x00"+r.Path] = i + 1
			}
			got := resultSet(g)
			delete(got, pr.source+"\x00"+seed)
			part := tunePart(pr.externalID)
			mu.Lock()
			defer mu.Unlock()
			shown[part] += len(got)
			top10[part] += min(10, len(ranked))
			top20[part] += min(20, len(ranked))
			for k := range got {
				if src, p, ok := strings.Cut(k, "\x00"); ok && nf.Code(nf.SourceID(src), p) != "" {
					noiseShown[part]++
				}
			}
			sizes[part] = append(sizes[part], len(got)+1)
			for _, f := range in {
				if f.Path == seed {
					continue
				}
				others[part]++
				if got[pr.source+"\x00"+f.Path] {
					hits[part]++
				}
				if at := rank[pr.source+"\x00"+f.Path]; at > 0 && at <= 10 {
					at10[part]++
				}
				if at := rank[pr.source+"\x00"+f.Path]; at > 0 && at <= 20 {
					at20[part]++
				}
				if nf.Code(pr.sourceID, f.Path) == "" {
					cOthers[part]++
					if got[pr.source+"\x00"+f.Path] {
						cHits[part]++
					}
					if at := rank[pr.source+"\x00"+f.Path]; at > 0 && at <= 20 {
						cAt20[part]++
					}
				}
			}
		}()
	}
	wg.Wait()
	for i, name := range []string{"tune", "check"} {
		n := float64(max(others[i], 1))
		t.Logf("%s: PRs %d · files %d · recall@10 %.1f%% · recall@20 %.1f%% · recall(shown) %.1f%% · precision %.2f%% · precision@10 %.1f%% · precision@20 %.1f%% · median result files %.0f", name,
			len(sizes[i]), others[i], 100*float64(at10[i])/n, 100*float64(at20[i])/n, 100*float64(hits[i])/n,
			100*float64(hits[i])/float64(max(shown[i], 1)), 100*float64(at10[i])/float64(max(top10[i], 1)), 100*float64(at20[i])/float64(max(top20[i], 1)), medianInt(sizes[i]))
		c := float64(max(cOthers[i], 1))
		t.Logf("%s (code files only): files %d · recall@20 %.1f%% · recall(shown) %.1f%% · precision %.2f%% · noise in shown %.1f%%", name,
			cOthers[i], 100*float64(cAt20[i])/c, 100*float64(cHits[i])/c, 100*float64(cHits[i])/float64(max(shown[i], 1)),
			100*float64(noiseShown[i])/float64(max(shown[i], 1)))
	}
}

// tunePart puts a PR in the tuning (0) or the checking (1) half.
func tunePart(pr string) int {
	f := fnv.New64a()
	f.Write([]byte("atlas-tune-v1\x00" + pr))
	return int(f.Sum64() % 2)
}
