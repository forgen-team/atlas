package terms

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"fmt"
	"path/filepath"
	"reflect"
	"slices"
	"testing"

	"github.com/forgen-team/atlas/internal/store"
	wsmigrations "github.com/forgen-team/atlas/migrations/workspace"
)

func TestRomanPattern(t *testing.T) {
	for word, cases := range map[string]map[string]bool{
		"청구": {"chunggu": true, "cheonggu": true, "chunggoo": true, "chunk": false, "chungguseo": false, "billing": false},
		"단보": {"danbo": true, "tanbo": true, "danbook": false},
		"도장": {"dojang": true, "tojang": true, "tangent": false},
		"산재": {"sanjae": true, "sanje": true},
	} {
		re := romanPattern(word)
		if re == nil {
			t.Fatalf("%s: no pattern", word)
		}
		for tok, want := range cases {
			if got := re.MatchString(tok); got != want {
				t.Errorf("%s ~ %s = %v, want %v", word, tok, got, want)
			}
		}
	}
	for _, word := range []string{"핀", "pin", "청구A", ""} {
		if romanPattern(word) != nil {
			t.Errorf("%q: one syllable or non-Hangul has no pattern", word)
		}
	}
}

func TestRomanForms(t *testing.T) {
	for word, want := range map[string][]string{
		"청구서":  {"청구서", "청구"},
		"청구":   {"청구"},
		"단체보험": {"단체보험", "단체보", "단체", "단보"},
		"핀":    nil,
	} {
		if got := romanForms(word); !reflect.DeepEqual(got, want) {
			t.Errorf("romanForms(%s) = %v, want %v", word, got, want)
		}
	}
}

// TestLoadRomanized: a path or identifier word that spells a question word
// in Latin letters is its alias only when the files carrying it write the
// word far more than the workspace does — src/chunggu for 청구 (and for
// 청구서, its leading part; danbo for 단체보험, its short form); not src/sale
// for 사레 (those files never write it), not a one-file name.
func TestLoadRomanized(t *testing.T) {
	db := romanFixture(t, map[string]string{
		"src/chunggu/routes/before.ts":   "// 청구 집계\nexport const before = 1\n",
		"src/chunggu/services/sam.ts":    "// 청구서 파일을 만든다\nexport function F010청구서생성() {}\n",
		"src/chunggu/models/danbo.ts":    "// 단체보험 청구서\nexport class DanboModel {}\n",
		"src/chunggu/utils/status.ts":    "// 청구 상태\nexport const s = 1\n",
		"apps/web/views/danbo/Panel.vue": "<template>단체보험</template>\n",
		"apps/web/views/danbo/List.vue":  "<template>단체보험 목록</template>\n",
		"src/sale/a.ts":                  "export const sale = 1\n",
		"src/sale/b.ts":                  "export const sale = 2\n",
		"src/sale/c.ts":                  "export const sale = 3\n",
		"src/suri/one.ts":              "// 수리\n",
	}, 24)
	x, err := Load(context.Background(), db)
	if err != nil {
		t.Fatal(err)
	}
	for question, want := range map[string]map[string][]string{
		"단체보험 청구는 어떻게 돌아가? 청구서 만들 때": {"청구": {"chunggu"}, "청구서": {"chunggu"}, "단체보험": {"danbo"}},
		"사레 들리면":  {"사레": nil},
		"수리 기록은?": {"수리": nil}, // one file under src/suri
	} {
		got := map[string][]string{}
		for _, c := range x.Concepts(question) {
			if _, ok := want[c.Key]; !ok {
				continue
			}
			for _, term := range c.Terms {
				if term == "chunggu" || term == "danbo" || term == "sale" || term == "suri" {
					got[c.Key] = append(got[c.Key], term)
				}
			}
			if len(got[c.Key]) > 0 != slices.Contains(c.From, FromCode) {
				t.Errorf("%s: From %v does not say code", c.Key, c.From)
			}
		}
		for k, w := range want {
			if !reflect.DeepEqual(got[k], w) {
				t.Errorf("%q: %s → %v, want %v", question, k, got[k], w)
			}
		}
	}
}

// romanFixture is a workspace with one done snapshot holding files (and
// filler files writing none of the words, the workspace's own rate).
func romanFixture(t *testing.T, files map[string]string, filler int) *sql.DB {
	t.Helper()
	ctx := context.Background()
	st, err := store.Open(filepath.Join(t.TempDir(), "ws.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	if err := st.Migrate(ctx, wsmigrations.Files); err != nil {
		t.Fatal(err)
	}
	db := st.DB()
	exec := func(q string, args ...any) {
		t.Helper()
		if _, err := db.Exec(q, args...); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
	}
	exec(`INSERT INTO sources (id, workspace_id, kind, name, config_json) VALUES ('S', 'W', 'git', 'clinic', '{}')`)
	exec(`INSERT INTO snapshots (id, source_id, commit_sha, taken_at, analyzer_version, status) VALUES ('N', 'S', 'abc', '2026-01-02', '1', 'done')`)
	all := map[string]string{}
	for p, c := range files {
		all[p] = c
	}
	for i := range filler {
		all[fmt.Sprintf("src/desk/part%02d.ts", i)] = fmt.Sprintf("export const part%d = %d\n", i, i)
	}
	paths := make([]string, 0, len(all))
	for p := range all {
		paths = append(paths, p)
	}
	slices.Sort(paths)
	for _, p := range paths {
		sum := sha256.Sum256([]byte(all[p]))
		hash := hex.EncodeToString(sum[:])
		exec(`INSERT OR IGNORE INTO file_blobs (content_hash, content) VALUES (?, ?)`, hash, all[p])
		exec(`INSERT INTO files (snapshot_id, path, lang, lines, content_hash) VALUES ('N', ?, 'typescript', 2, ?)`, p, hash)
	}
	return db
}
