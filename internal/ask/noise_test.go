package ask

import (
	"testing"

	"github.com/forgen-team/atlas/internal/evidence"
	"github.com/forgen-team/atlas/internal/filerole"
)

// A test file that mentions the question's words stays out of the pack
// unless the noise is asked for (DESIGN §12.1 "노이즈 빼기").
func TestPackLeavesOutTests(t *testing.T) {
	d := openDB(t)
	var snap string
	if err := d.QueryRow(`SELECT id FROM snapshots LIMIT 1`).Scan(&snap); err != nil {
		t.Fatal(err)
	}
	const spec = "src/auth/token.spec.ts"
	content := "import { createAuthToken } from './token'\ntest('createAuthToken ttl 30', () => {\n  expect(createAuthToken('u')).toBeTruthy()\n})\n"
	if _, err := d.Exec(`INSERT INTO file_blobs (content_hash, content) VALUES ('spec', ?)`, content); err != nil {
		t.Fatal(err)
	}
	res, err := d.Exec(`INSERT INTO files (snapshot_id, path, lang, lines, content_hash) VALUES (?, ?, 'typescript', 4, 'spec')`, snap, spec)
	if err != nil {
		t.Fatal(err)
	}
	fid, _ := res.LastInsertId()
	if _, err := d.Exec(`INSERT INTO code_fts (rowid, path, content) VALUES (?, ?, ?)`, fid, spec, content); err != nil {
		t.Fatal(err)
	}
	has := func(p Pack) bool {
		for _, it := range p.Items {
			if it.Evidence.Locator.Path == spec {
				return true
			}
		}
		return false
	}
	def, err := BuildPack(ctx, d, ws, tokenQ)
	if err != nil {
		t.Fatal(err)
	}
	all, err := BuildPack(filerole.WithNoise(ctx, true), d, ws, tokenQ)
	if err != nil {
		t.Fatal(err)
	}
	if has(def) || def.Hidden == 0 {
		t.Errorf("default pack: has spec %v, hidden %d", has(def), def.Hidden)
	}
	if !has(all) || all.Hidden != 0 {
		t.Errorf("pack with noise: has spec %v, hidden %d", has(all), all.Hidden)
	}
}

func TestDocRepoGrade(t *testing.T) {
	docRefs := map[string]bool{"E1": true, "E2": false} // E1 code span in a doc repository, E2 in a code repository, E3 a document
	cases := []struct {
		grade string
		refs  []string
		want  string
	}{
		{evidence.GradeCode, []string{"E1"}, evidence.GradeDoc},
		{evidence.GradeCode, []string{"E1", "E3"}, evidence.GradeDoc},
		{evidence.GradeCode, []string{"E1", "E2"}, evidence.GradeCode},
		{evidence.GradeCode, []string{"E3"}, evidence.GradeCode},
		{evidence.GradeInferred, []string{"E1"}, evidence.GradeInferred},
	}
	for _, c := range cases {
		if got := docRepoGrade(c.grade, c.refs, docRefs); got != c.want {
			t.Errorf("docRepoGrade(%s, %v) = %s, want %s", c.grade, c.refs, got, c.want)
		}
	}
}
