package changes

import (
	"context"
	"errors"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/forgen-team/atlas/internal/connector/git"
	"github.com/forgen-team/atlas/internal/flow"
	"github.com/forgen-team/atlas/internal/store"
	wsmigrations "github.com/forgen-team/atlas/migrations/workspace"
)

func server(withUsers bool, orders string) string {
	s := "import express from 'express'\nconst app = express()\n"
	if withUsers {
		s += "app.get('/users', async (req, res) => { res.json([]) })\n"
	}
	return s + "app.get('/orders', async (req, res) => { res.json(" + orders + ") })\n"
}

func breakKeys(list []NoteBreak) string {
	var out []string
	for _, b := range list {
		out = append(out, b.Key)
	}
	return strings.Join(out, ",")
}

// TestNote: a week over every repository — the backend takes a route away
// that the frontend still calls (missed, the call still), one feature
// changed in both repositories is one item, and once the frontend's newest
// snapshot stops calling it the same week reads it as settled, while the
// row's own judgment (Get, at its time) stays as recorded.
func TestNote(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git is not installed")
	}
	ctx := context.Background()
	st, err := store.Open(filepath.Join(t.TempDir(), "w.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	if err := st.Migrate(ctx, wsmigrations.Files); err != nil {
		t.Fatal(err)
	}
	d := st.DB()
	api := filepath.Join(t.TempDir(), "shop-api")
	write(t, api, "package.json", `{"name": "shop-api", "dependencies": {"express": "^4"}}`)
	write(t, api, "src/server.ts", server(true, "[]"))
	gitIn(t, api, "init", "-q", "-b", "main")
	gitIn(t, api, "add", "-A")
	gitIn(t, api, "commit", "-q", "-m", "first")
	web := filepath.Join(t.TempDir(), "shop-web")
	write(t, web, "package.json", `{"name": "shop-web"}`)
	write(t, web, "src/users.ts", "export async function loadUsers() {\n  return fetch('/users').then((r) => r.json())\n}\n")
	write(t, web, "src/orders.ts", "export async function loadOrders() {\n  return fetch('/orders').then((r) => r.json())\n}\n")
	gitIn(t, web, "init", "-q", "-b", "main")
	gitIn(t, web, "add", "-A")
	gitIn(t, web, "commit", "-q", "-m", "first")
	var srcs []git.Source
	for _, dir := range []string{api, web} {
		s, _, err := git.Register(ctx, d, "ws", dir)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := git.SetBase(ctx, d, s.ID, "main"); err != nil {
			t.Fatal(err)
		}
		srcs = append(srcs, s)
	}
	current := []flow.Feature{
		{ID: "order", Name: "주문", Files: []string{"shop-api:src/server.ts", "shop-web:src/orders.ts"}},
		{ID: "user", Name: "회원", Files: []string{"shop-web:src/users.ts"}},
	}
	features := func(context.Context) ([]flow.Feature, error) { return current, nil }
	record := func() {
		t.Helper()
		for _, s := range srcs {
			collect(t, ctx, d, s.ID)
		}
		if _, err := Record(ctx, d, "ws", features); err != nil {
			t.Fatal(err)
		}
	}
	record()
	// first records only: no week to tell yet
	if weeks, _, err := Weeks(ctx, d, time.UTC, ""); err != nil || len(weeks) != 0 {
		t.Fatalf("weeks of first records: %+v %v", weeks, err)
	}
	if _, err := Note(ctx, d, time.UTC, mondayOf(time.Now(), time.UTC)); !errors.Is(err, ErrNotFound) {
		t.Fatalf("note of first records: %v, want ErrNotFound", err)
	}

	// the backend drops GET /users and changes the orders; the frontend changes the orders too
	write(t, api, "src/server.ts", server(false, "[1]"))
	gitIn(t, api, "add", "-A")
	gitIn(t, api, "commit", "-q", "-m", "drop users")
	write(t, web, "src/orders.ts", "export async function loadOrders() {\n  return fetch('/orders').then((r) => r.json()).then((l) => l.reverse())\n}\n")
	gitIn(t, web, "add", "-A")
	gitIn(t, web, "commit", "-q", "-m", "orders newest first")
	record()

	loc := time.UTC
	start := mondayOf(time.Now(), loc)
	n, err := Note(ctx, d, loc, start)
	if err != nil {
		t.Fatal(err)
	}
	if breakKeys(n.Missed) != "break:shop-api:route:GET /users" || len(n.Unchecked) != 0 || len(n.Settled) != 0 {
		t.Fatalf("missed %q unchecked %q settled %q", breakKeys(n.Missed), breakKeys(n.Unchecked), breakKeys(n.Settled))
	}
	m := n.Missed[0]
	if m.Still != 1 || len(m.Users) != 1 || m.Users[0].File != "shop-web:src/users.ts" || !m.Users[0].Still || m.Repo != "shop-api" || m.ChangeID == "" || m.Commit == "" {
		t.Fatalf("missed: %+v", m)
	}
	if len(n.Changed) != 1 || n.Changed[0].Key != "feature:order" || len(n.Changed[0].Repos) != 2 ||
		n.Changed[0].Repos[0].Repo != "shop-api" || n.Changed[0].Repos[1].Repo != "shop-web" || len(n.Changed[0].Repos[1].Symbols) == 0 {
		t.Fatalf("changed: %+v", n.Changed)
	}
	if len(n.Repos) != 2 || n.Commits != 2 || n.Start != start || n.JudgedAt == "" || n.Story != nil {
		t.Fatalf("week: repos %+v commits %d start %s judged %q", n.Repos, n.Commits, n.Start, n.JudgedAt)
	}
	for _, r := range n.Repos {
		if r.Commits != 1 || r.From == "" || r.To == "" || r.From == r.To {
			t.Fatalf("repo: %+v", r)
		}
	}
	weeks, _, err := Weeks(ctx, d, loc, "")
	if err != nil || len(weeks) != 1 || weeks[0].Missed != 1 || weeks[0].Unchecked != 0 {
		t.Fatalf("weeks: %+v %v", weeks, err)
	}
	apiRow := m.ChangeID

	// the frontend stops calling it: the same week now reads it as settled
	write(t, web, "src/users.ts", "export async function loadUsers() {\n  return fetch('/members').then((r) => r.json())\n}\n")
	gitIn(t, web, "add", "-A")
	gitIn(t, web, "commit", "-q", "-m", "members")
	record()
	n, err = Note(ctx, d, loc, start)
	if err != nil {
		t.Fatal(err)
	}
	if len(n.Missed) != 0 || breakKeys(n.Settled) != "break:shop-api:route:GET /users" || n.Settled[0].Still != 0 || !n.Settled[0].Checked {
		t.Fatalf("after the fix: missed %q settled %+v", breakKeys(n.Missed), n.Settled)
	}
	if weeks, _, err = Weeks(ctx, d, loc, ""); err != nil || weeks[0].Missed != 0 {
		t.Fatalf("weeks after the fix: %+v %v", weeks, err)
	}
	// the row itself is still judged at its own time
	c, err := Get(ctx, d, apiRow)
	if err != nil || len(c.Features.Breaking) != 1 || c.Features.Breaking[0].Still != 1 {
		t.Fatalf("row at its time: %+v %v", c.Features.Breaking, err)
	}

	// any day of the week is its week; a week without rows is not found; a bad date is not a week
	day, _ := time.Parse("2006-01-02", start)
	if again, err := Note(ctx, d, loc, day.AddDate(0, 0, 3).Format("2006-01-02")); err != nil || again.Start != start {
		t.Fatalf("mid-week: %s %v", again.Start, err)
	}
	if _, err := Note(ctx, d, loc, day.AddDate(0, 0, -7).Format("2006-01-02")); err != ErrNotFound {
		t.Fatalf("week before: %v", err)
	}
	if _, err := Note(ctx, d, loc, "2026-13-40"); err == nil || !strings.Contains(err.Error(), ErrBadWeek.Error()) {
		t.Fatalf("bad week: %v", err)
	}
}

func mondayOf(t time.Time, loc *time.Location) string {
	t = t.In(loc)
	y, m, dd := t.Date()
	return time.Date(y, m, dd-(int(t.Weekday())+6)%7, 0, 0, 0, 0, loc).Format("2006-01-02")
}

// TestNoteWeekBounds: a row goes to the week of its commit time in the
// workspace's zone — Sunday 23:59 and Monday 00:00 there are two weeks.
func TestNoteWeekBounds(t *testing.T) {
	seoul := time.FixedZone("KST", 9*3600)
	sun := time.Date(2026, 12, 20, 23, 59, 0, 0, seoul)
	mon := time.Date(2026, 12, 21, 0, 0, 0, 0, seoul)
	got := byWeekStart([]stamp{{id: "a", at: sun.UTC()}, {id: "b", at: mon.UTC()}}, seoul)
	if len(got["2026-12-14"]) != 1 || got["2026-12-14"][0].id != "a" || len(got["2026-12-21"]) != 1 || got["2026-12-21"][0].id != "b" {
		t.Fatalf("weeks: %+v", got)
	}
	// in UTC both are on Sunday or Monday the other way round
	if utc := byWeekStart([]stamp{{id: "a", at: sun.UTC()}, {id: "b", at: mon.UTC()}}, time.UTC); len(utc["2026-12-14"]) != 2 {
		t.Fatalf("utc weeks: %+v", utc)
	}
}
