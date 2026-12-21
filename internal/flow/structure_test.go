package flow

import (
	"errors"
	"reflect"
	"slices"
	"testing"
)

func TestStructureMap(t *testing.T) {
	db := fixture(t)
	// outside addresses: a real service, a setting of generic words, a
	// Korean setting name, a call that reaches a route (http edge at fAPI:4),
	// two deployments of one outside service, a deployment of shop-backend
	for _, x := range []struct {
		file int64
		line int
		key  string
		via  string
	}{
		{fAPI, 20, "addr:rocket-chat", "http"},
		{fOther, 3, "addr:rocket-chat", "http"},
		{fService, 30, "addr:rocket-chat", "http"},
		{fAPI, 21, "addr:space-key", "http"},
		{fAPI, 22, "addr:가맹기관기호", "http"},
		{fAPI, 4, "addr:pay-api", "http"},
		{fService, 31, "name:messages-backend-*-post", "invoke"},
		{fService, 32, "name:messages-backend-*-cancel", "invoke"},
		{fAPI, 23, "name:shop-backend-*-private", "invoke"},
	} {
		run(t, db, `INSERT INTO external_targets (file_id, line, key, via) VALUES (?, ?, ?, ?)`, x.file, x.line, x.key, x.via)
	}
	run(t, db, `INSERT INTO routes (id, file_id, method, path_pattern, framework) VALUES (90, ?, NULL, '/admin/users', 'vue-router')`, fPage)
	run(t, db, `INSERT INTO routes (id, file_id, method, path_pattern, framework) VALUES (91, ?, NULL, '/orders', 'vue-router')`, fPage)

	v, err := StructureMap(ctx, db)
	if err != nil {
		t.Fatal(err)
	}
	nodes := map[string]SysNode{}
	for _, n := range v.Nodes {
		nodes[n.ID] = n
	}
	var ext []string
	for _, n := range v.Nodes {
		if n.Kind == "ext" {
			ext = append(ext, n.ID)
		}
	}
	if want := []string{"ext:messages-backend", "ext:rocket-chat"}; !reflect.DeepEqual(ext, want) {
		t.Fatalf("outside services %v, want %v (no settings, no reached address, deployments merged)", ext, want)
	}
	if n := nodes["ext:rocket-chat"]; n.Files != 3 || len(n.Items) != 3 {
		t.Errorf("rocket-chat %+v", n)
	}
	edges := map[string]SysEdge{}
	for _, e := range v.Edges {
		edges[e.ID] = e
	}
	for _, id := range []string{"src:SRC_FE>ext:rocket-chat:http", "src:SRC_BE>ext:rocket-chat:http", "src:SRC_BE>ext:messages-backend:http", "src:SRC_FE>src:SRC_BE:http:deploy"} {
		if _, ok := edges[id]; !ok {
			t.Errorf("no edge %s in %v", id, slices.Collect(mapKeys(edges)))
		}
	}
	if e := edges["src:SRC_BE>ext:messages-backend:http"]; e.Count != 2 {
		t.Errorf("messages-backend line %+v, want 2 calls", e)
	}

	var users []string
	for _, u := range v.Users {
		users = append(users, u.ID+"="+u.Name)
	}
	if want := []string{"user:shop=shop 사용자", "user:shop:admin=shop 관리자"}; !reflect.DeepEqual(users, want) {
		t.Fatalf("users %v, want %v", users, want)
	}
	if u := v.Users[1]; !u.Auto || !reflect.DeepEqual(u.Apps, []string{"SRC_FE"}) || len(u.Evidence) != 1 {
		t.Errorf("admin guess %+v", u)
	}
	if n := nodes["user:shop"]; n.Kind != "user" {
		t.Errorf("user node %+v", n)
	}
	if _, ok := edges["user:shop>src:SRC_FE:use"]; !ok {
		t.Errorf("no use line")
	}

	// people rename one, turn the other off and add their own
	edits := []UserEdit{
		{ID: "user:shop", Name: "고객", Apps: []string{"SRC_FE"}},
		{ID: "user:shop:admin", Off: true},
		{ID: "user:c1", Name: "콜센터", Apps: []string{"SRC_FE", "SRC_GONE"}, Added: true},
	}
	if err := SaveUserEdits(ctx, db, edits); err != nil {
		t.Fatal(err)
	}
	v, err = StructureMap(ctx, db)
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]UserType{}
	for _, u := range v.Users {
		got[u.ID] = u
	}
	if u := got["user:shop"]; u.Name != "고객" || !u.Edited || u.GuessName != "shop 사용자" {
		t.Errorf("renamed %+v", u)
	}
	if u := got["user:shop:admin"]; !u.Off || !u.Edited {
		t.Errorf("off %+v", u)
	}
	if u := got["user:c1"]; u.Auto || u.Name != "콜센터" || !reflect.DeepEqual(u.Apps, []string{"SRC_FE"}) {
		t.Errorf("added %+v (an app no longer there is dropped)", u)
	}
	for _, n := range v.Nodes {
		if n.ID == "user:shop:admin" {
			t.Errorf("a user type turned off is still drawn")
		}
	}
}

func mapKeys[V any](m map[string]V) func(func(string) bool) {
	return func(yield func(string) bool) {
		for k := range m {
			if !yield(k) {
				return
			}
		}
	}
}

func TestSaveUserEditsRefuses(t *testing.T) {
	db := fixture(t)
	for _, bad := range [][]UserEdit{
		{{ID: "x"}},
		{{ID: "user:a"}, {ID: "user:a"}},
		{{ID: "user:a", Added: true, Name: " "}},
	} {
		if err := SaveUserEdits(ctx, db, bad); !errors.Is(err, ErrBadUsers) {
			t.Errorf("%+v: %v, want ErrBadUsers", bad, err)
		}
	}
	if err := SaveUserEdits(ctx, db, nil); err != nil {
		t.Fatal(err)
	}
	got, err := LoadUserEdits(ctx, db)
	if err != nil || len(got) != 0 {
		t.Errorf("reset %v %v", got, err)
	}
}

func TestServiceLabel(t *testing.T) {
	for key, want := range map[string]string{
		"addr:rocket-chat":                   "rocket-chat",
		"addr:space-key":                     "",
		"addr:value":                         "",
		"addr:인증서발급기관기호":                     "",
		"name:messages-backend-*-post":       "messages-backend",
		"addr:soo-integration-private":       "soo-integration-private",
		"name:crm-backend-private-api-*-erp": "crm-backend-private-api",
	} {
		if got := serviceLabel(key); got != want {
			t.Errorf("serviceLabel(%q) = %q, want %q", key, got, want)
		}
	}
}
