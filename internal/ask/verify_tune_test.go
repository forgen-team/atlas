package ask

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"regexp"
	"strconv"
	"strings"
	"testing"

	"github.com/forgen-team/atlas/internal/llm"
	"github.com/forgen-team/atlas/internal/store"
	"github.com/forgen-team/atlas/internal/verify"
	wsmigrations "github.com/forgen-team/atlas/migrations/workspace"
)

// TestTuneVerify re-runs the citation check on every stored question turn
// (its pack and the model's raw output) — no model call — and prints each
// sentence the check drops with what it cited, to sort the false drops by
// cause. Read-only on the copy apart from migrations.
//
//	ATLAS_TUNE_DB=<workspace .db copy> go test -run TestTuneVerify -v ./internal/ask
func TestTuneVerify(t *testing.T) {
	path := os.Getenv("ATLAS_TUNE_DB")
	if path == "" {
		t.Skip("set ATLAS_TUNE_DB to a workspace database copy")
	}
	ctx := context.Background()
	st, err := store.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	if err := st.Migrate(ctx, wsmigrations.Files); err != nil {
		t.Fatal(err)
	}
	db := st.DB()
	rows, err := db.QueryContext(ctx, `SELECT t.id, t.pack_json, o.raw FROM ask_turns t JOIN llm_outputs o ON o.llm_call_id = t.llm_call_id ORDER BY t.created_at, t.id`)
	if err != nil {
		t.Fatal(err)
	}
	type turn struct{ id, pack, raw string }
	var turns []turn
	for rows.Next() {
		var x turn
		if err := rows.Scan(&x.id, &x.pack, &x.raw); err != nil {
			t.Fatal(err)
		}
		turns = append(turns, x)
	}
	rows.Close()
	var kept, dropped, sentences, fakeN, fakeKept int
	reasons := map[string]int{}
	for _, x := range turns {
		var pack Pack
		if err := json.Unmarshal([]byte(x.pack), &pack); err != nil {
			t.Fatalf("%s: %v", x.id, err)
		}
		text := x.raw
		var cli struct {
			Result string `json:"result"`
		}
		if json.Unmarshal([]byte(x.raw), &cli) == nil && cli.Result != "" {
			text = cli.Result // claude CLI envelope
		}
		out, err := llm.DecodeJSON[modelOutput](text)
		if err != nil {
			t.Logf("%s: raw is not the schema: %v", x.id, err)
			continue
		}
		refs := make([]string, len(pack.Items))
		for i, it := range pack.Items {
			refs[i] = it.Ref
		}
		_, log, err := Verify(ctx, db, pack, refs, out)
		if err != nil {
			t.Fatalf("%s: %v", x.id, err)
		}
		// Fabrications: each kept sentence with one value changed must be dropped.
		var fakes []sentence
		for _, e := range log {
			if e.Status != verify.StatusKept {
				continue
			}
			s := out.Answer[e.Index]
			if m := reTuneNum.FindStringSubmatchIndex(s.Text); m != nil {
				n, _ := strconv.Atoi(s.Text[m[2]:m[3]])
				fakes = append(fakes, sentence{Sentence: verify.Sentence{Text: s.Text[:m[2]] + strconv.Itoa(n*10+7) + s.Text[m[3]:], EvidenceIDs: s.EvidenceIDs}})
			}
			if m := reTuneIdent.FindStringSubmatchIndex(s.Text); m != nil {
				fakes = append(fakes, sentence{Sentence: verify.Sentence{Text: s.Text[:m[3]] + "Zq" + s.Text[m[3]:], EvidenceIDs: s.EvidenceIDs}})
			}
		}
		if len(fakes) > 0 {
			_, flog, err := Verify(ctx, db, pack, refs, modelOutput{Answer: fakes})
			if err != nil {
				t.Fatal(err)
			}
			for _, e := range flog {
				fakeN++
				if e.Status == verify.StatusKept {
					fakeKept++
					if os.Getenv("ATLAS_TUNE_FAKES") != "" {
						fmt.Printf("FAKE KEPT: %s\n", e.Text)
					}
				}
			}
		}
		for _, e := range log {
			sentences++
			if e.Status == "kept" {
				kept++
				continue
			}
			dropped++
			reasons[e.Status+"/"+e.Reason]++
			if os.Getenv("ATLAS_TUNE_QUIET") != "" {
				continue
			}
			s := out.Answer[e.Index]
			fmt.Printf("\n### %s #%d %s/%s missing=%q\nTEXT: %s\n", x.id, e.Index, e.Status, e.Reason, e.Missing, e.Text)
			if strings.TrimSpace(s.Quote) != "" {
				fmt.Printf("QUOTE: %q\n", s.Quote)
			}
			for _, r := range s.EvidenceIDs {
				it, ok := pack.Find(strings.ToUpper(strings.Trim(strings.TrimSpace(r), "[]()")))
				if !ok {
					fmt.Printf("  %s: (not in pack)\n", r)
					continue
				}
				fmt.Printf("  %s [%s %s] loc=%+v\n    %q\n", it.Ref, it.Evidence.Kind, it.Label, it.Evidence.Locator, clipTune(it.Evidence.Quote, 700))
			}
		}
	}
	t.Logf("turns %d · sentences %d · kept %d · dropped %d · %v · fabricated %d kept %d", len(turns), sentences, kept, dropped, reasons, fakeN, fakeKept)
}

var (
	reTuneNum   = regexp.MustCompile(`(?:^|[^0-9A-Za-z_#.])([0-9]{2,})(?:[^0-9A-Za-z_]|$)`)
	reTuneIdent = regexp.MustCompile("`([A-Za-z_][A-Za-z0-9_]{3,})`")
)

func clipTune(s string, n int) string {
	r := []rune(s)
	if len(r) > n {
		return string(r[:n]) + "…"
	}
	return s
}
