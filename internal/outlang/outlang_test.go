package outlang

import (
	"context"
	"errors"
	"path/filepath"
	"strings"
	"testing"

	"github.com/forgen-team/atlas/internal/store"
	wsmigrations "github.com/forgen-team/atlas/migrations/workspace"
)

func TestResolveOrder(t *testing.T) {
	ctx := context.Background()
	st, err := store.Open(filepath.Join(t.TempDir(), "w.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	if err := st.Migrate(ctx, wsmigrations.Files); err != nil {
		t.Fatal(err)
	}
	db := st.DB()
	env := ""
	old := Getenv
	Getenv = func(string) string { return env }
	t.Cleanup(func() { Getenv = old })

	if r, err := Resolve(ctx, db); err != nil || r.Lang != KO || r.Source != SourceDefault {
		t.Fatalf("unset: %+v %v", r, err)
	}
	if err := Save(ctx, db, EN); err != nil {
		t.Fatal(err)
	}
	if r, _ := Resolve(ctx, db); r.Lang != EN || r.Source != SourceStored || r.Stored != EN {
		t.Fatalf("stored: %+v", r)
	}
	env = " KO "
	if r, _ := Resolve(ctx, db); r.Lang != KO || r.Source != SourceEnv || r.Stored != EN || r.Env != KO {
		t.Fatalf("env: %+v", r)
	}
	env = "fr" // unknown: ignored, the stored value applies
	if r, _ := Resolve(ctx, db); r.Lang != EN || r.Source != SourceStored || r.Env != "" {
		t.Fatalf("unknown env: %+v", r)
	}
	if err := Save(ctx, db, "fr"); !errors.Is(err, ErrInvalid) {
		t.Fatalf("save fr: %v", err)
	}
}

func TestFill(t *testing.T) {
	tmpl := "Task.\n- name: {limit}.\n{language}"
	en := EN.Fill(tmpl, "limit", "at most 40 characters", "20자 이내")
	ko := KO.Fill(tmpl, "limit", "at most 40 characters", "20자 이내")
	if !strings.Contains(en, "at most 40 characters") || !strings.Contains(en, "Write the output in English.") || strings.Contains(en, "{") {
		t.Fatalf("en:\n%s", en)
	}
	if !strings.Contains(ko, "20자 이내") || !strings.Contains(ko, "Write the output in Korean (한국어).") {
		t.Fatalf("ko:\n%s", ko)
	}
}

func TestForQuestion(t *testing.T) {
	cases := []struct {
		q    string
		l    Lang
		want Lang
	}{
		{"주문이 취소되면 어떻게 되나요?", EN, KO},
		{"`cancelOrder` 는 결제를 되돌리나요?", EN, KO},
		{"What happens when an order is cancelled?", EN, EN},
		{"What happens when an order is cancelled?", KO, KO},
		{"cancelOrder", KO, KO},
	}
	for _, c := range cases {
		if got := ForQuestion(c.q, c.l); got != c.want {
			t.Errorf("ForQuestion(%q, %s) = %s, want %s", c.q, c.l, got, c.want)
		}
	}
}

func TestOfQuestion(t *testing.T) {
	cases := []struct {
		q    string
		want Lang
	}{
		{"주문 취소를 바꾸면 어디가 깨질까?", KO},
		{"What breaks if I change `cancelOrder`?", EN},
		{"`cancelOrder` `src/pay.ts`", "fb"},
		{"cancelOrder src/pay.ts#calc", "fb"},
		{"", "fb"},
	}
	for _, c := range cases {
		if got := OfQuestion(c.q, "fb"); got != c.want {
			t.Errorf("OfQuestion(%q) = %s, want %s", c.q, got, c.want)
		}
	}
}
