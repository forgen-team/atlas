package git

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"testing"
)

// TestSubjects: only the commits of the range that touched the paths, newest
// first, merge boilerplate and repeats left out.
func TestSubjects(t *testing.T) {
	dir := t.TempDir()
	tgit(t, dir, "init", "-q", "-b", "main")
	write := func(name, body, msg string) {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
		tgit(t, dir, "add", name)
		tgit(t, dir, "commit", "-q", "-m", msg)
	}
	write("a.ts", "1", "start")
	from := tgit(t, dir, "rev-parse", "HEAD")
	write("a.ts", "2", "쿠폰 목록에서 만료 쿠폰을 뺀다")
	write("b.ts", "1", "unrelated b")
	write("a.ts", "3", "Merge branch 'x' into main")
	write("a.ts", "4", "쿠폰 목록에서 만료 쿠폰을 뺀다")
	write("a.ts", "5", "fix: 쿠폰 정렬")
	to := tgit(t, dir, "rev-parse", "HEAD")

	got, err := Subjects(context.Background(), dir, from, to, []string{"a.ts"}, 5)
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{"fix: 쿠폰 정렬", "쿠폰 목록에서 만료 쿠폰을 뺀다"}; !slices.Equal(got, want) {
		t.Fatalf("subjects of a.ts = %q, want %q", got, want)
	}
	all, err := Subjects(context.Background(), dir, from, to, nil, 1)
	if err != nil || len(all) != 1 || all[0] != "fix: 쿠폰 정렬" {
		t.Fatalf("subjects of all, max 1 = %q, %v", all, err)
	}
}
