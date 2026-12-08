package extract

import "testing"

func TestRouteSegment(t *testing.T) {
	for in, want := range map[string]string{
		"users": "users", "[id]": ":id", "[...slug]": ":slug*", "[[...slug]]": ":slug*",
		"(shop)": "", "@modal": "", "(.)photo": "photo", "(..)(..)photo": "photo", "user-[id]": "user-:id",
	} {
		if got := routeSegment(in); got != want {
			t.Errorf("routeSegment(%q) = %q, want %q", in, got, want)
		}
	}
}
