package git

import "testing"

func TestNormalizeURL(t *testing.T) {
	want := "bitbucket.org/acme/acme-shop-utilities"
	for _, u := range []string{
		"git@bitbucket.org:acme/acme-shop-utilities.git",
		"ssh://git@bitbucket.org/acme/acme-shop-utilities.git",
		"https://someone@bitbucket.org/acme/acme-shop-utilities.git/",
		"HTTPS://bitbucket.org/acme/Acme-Shop-Utilities",
	} {
		if got := NormalizeURL(u); got != want {
			t.Errorf("NormalizeURL(%q) = %q", u, got)
		}
	}
}

func TestLink(t *testing.T) {
	sources := []Source{
		{ID: "self", Name: "app", Origin: "git@host:org/app.git"},
		{ID: "byurl", Name: "utils-checkout", Origin: "https://host/org/utils.git"},
		{ID: "byname", Name: "shared"},
	}
	subs := []Submodule{
		{Path: "a", URL: "git@host:org/utils.git"},
		{Path: "b", URL: "../shared.git"},
		{Path: "c", URL: "git@host:org/unknown.git"},
		{Path: "d"},
	}
	Link(subs, "self", sources)
	for i, want := range []string{"byurl", "byname", "", ""} {
		if subs[i].LinkedSourceID != want {
			t.Errorf("%s linked %q, want %q", subs[i].Path, subs[i].LinkedSourceID, want)
		}
	}
}

func TestParseEntry(t *testing.T) {
	e, err := parseEntry("100644 blob 0123456789abcdef0123456789abcdef01234567     123\tsrc/a b.ts")
	if err != nil || e.Size != 123 || e.Path != "src/a b.ts" || e.Gitlink() {
		t.Fatalf("%+v %v", e, err)
	}
	e, err = parseEntry("160000 commit 0123456789abcdef0123456789abcdef01234567       -\tlibs/x")
	if err != nil || e.Size != -1 || !e.Gitlink() {
		t.Fatalf("%+v %v", e, err)
	}
}
