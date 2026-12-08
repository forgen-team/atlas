package graph

import (
	"fmt"
	"slices"
	"strings"
	"testing"
)

// areaFix builds components without a database: repositories by name, a
// component per (repository, folder path), routes and http edges.
type areaFix struct {
	comps   []*Component
	pinOnly []*Component
	cedges  map[edgeKey]int
	via     map[[2]string]int
	kept    decisions
}

func newAreaFix() *areaFix {
	return &areaFix{cedges: map[edgeKey]int{}, via: map[[2]string]int{},
		kept: decisions{areas: map[string]keptArea{}, pins: map[string]string{}}}
}

// comp adds a dir component; routes are server routes, one file each.
func (f *areaFix) comp(repo, role, path string, routes ...string) *Component {
	c := &Component{ID: repo + ":" + path, SourceID: repo, Source: repo, Name: path, Kind: KindDir, Role: role,
		Paths: []string{"src/" + path}, Files: 4}
	for _, r := range routes {
		c.Detail.Routes = append(c.Detail.Routes, Route{Method: "GET", Path: r, Framework: "fastify"})
		c.routeFiles = 1
	}
	f.comps = append(f.comps, c)
	return c
}

func (f *areaFix) http(from, to *Component, n int) {
	f.cedges[edgeKey{from.ID, to.ID, "http", "static"}] += n
}

func (f *areaFix) run() map[string]string {
	areas := groupAreas(f.comps, f.pinOnly, f.cedges, f.via, f.kept, "")
	names := map[string]string{}
	for _, a := range areas {
		names[a.ID] = a.Name
	}
	out := map[string]string{}
	for _, c := range f.comps {
		out[c.ID] = "-"
		if c.AreaID != "" {
			out[c.ID] = names[c.AreaID] + " " + c.AreaBasis
		}
	}
	return out
}

func wantAreas(t *testing.T, got map[string]string, want map[string]string) {
	t.Helper()
	var diff []string
	for id, w := range want {
		if got[id] != w {
			diff = append(diff, fmt.Sprintf("%s: got %q, want %q", id, got[id], w))
		}
	}
	slices.Sort(diff)
	if len(diff) > 0 {
		t.Error(strings.Join(diff, "\n"))
	}
}

func TestRouteWord(t *testing.T) {
	cases := map[string]string{
		"/v1/customers/:id/memos":      "customer",
		"/private-api/silson24/claims": "silson24",
		"/admin/boards":                "board",
		"/api/v2/{id}/record":          "record",
		"/bi/revenue":                  "", // a too-short first word is not skipped to the next one
		"/health":                      "",
		"/swagger.json":                "",
	}
	for in, want := range cases {
		if got := routeWord(in); got != want {
			t.Errorf("routeWord(%q) = %q, want %q", in, got, want)
		}
	}
	if got := repoToken("insurance-backend"); got != "insurance" {
		t.Errorf("repoToken = %q", got)
	}
	if got := repoToken("acme-web-frontend"); got != "acme" {
		t.Errorf("repoToken = %q", got)
	}
	if got := repoToken("web-frontend"); got != "" {
		t.Errorf("repoToken of a layer-only name = %q", got)
	}
}

// A back end folder no other repository has joins the area of its route
// path word when another repository calls those routes; the screens
// calling it follow by http majority.
func TestAreaByRoutePrefix(t *testing.T) {
	f := newAreaFix()
	be := f.comp("api", "be", "record", "/v1/record/:id", "/v1/record/:id/save", "/v1/record/list")
	screen := f.comp("web", "fe", "views/hiraSubmit")
	f.http(screen, be, 3)
	lone := f.comp("api", "be", "signing", "/signing/a", "/signing/b") // nobody calls it
	wantAreas(t, f.run(), map[string]string{be.ID: "record route", screen.ID: "record http", lone.ID: "-"})
}

// A screen takes the area most of its calls go to — direct or through an
// imported API module — and none when no area has more than half.
func TestAreaByHTTPMajority(t *testing.T) {
	f := newAreaFix()
	payBE := f.comp("api", "be", "payment")
	payFE := f.comp("web", "fe", "views/payment")
	setBE := f.comp("api", "be", "settings")
	setFE := f.comp("web", "fe", "views/settings")
	f.http(payFE, payBE, 1)
	f.http(setFE, setBE, 1)
	major := f.comp("web", "fe", "views/receipt")
	f.http(major, payBE, 3)
	f.http(major, setBE, 1)
	split := f.comp("web", "fe", "views/board")
	f.http(split, payBE, 2)
	f.http(split, setBE, 2)
	f.http(split, f.comp("api", "be", "misc"), 1)
	viaModule := f.comp("web", "fe", "views/cashier")
	f.via[[2]string{viaModule.ID, payBE.ID}] = 3
	viaFew := f.comp("web", "fe", "views/refund") // two files through a module: too weak
	f.via[[2]string{viaFew.ID, payBE.ID}] = 2
	wantAreas(t, f.run(), map[string]string{
		payFE.ID: "payment token", major.ID: "payment http", split.ID: "-", viaModule.ID: "payment http", viaFew.ID: "-",
	})
}

// A back end calling another service does not join that service's area.
func TestAreaHTTPDirection(t *testing.T) {
	f := newAreaFix()
	authBE := f.comp("auth-svc", "be", "auth")
	f.comp("web", "fe", "views/auth")
	caller := f.comp("api", "be", "jobs")
	f.http(caller, authBE, 5)
	wantAreas(t, f.run(), map[string]string{authBE.ID: "auth token", caller.ID: "-"})
}

// A service repository's components join the area named after it; a front
// end folder joins it only when it calls that repository.
func TestAreaByRepoName(t *testing.T) {
	f := newAreaFix()
	routes := f.comp("insurance-backend", "be", "routes", "/mall/a", "/mall/b")
	services := f.comp("insurance-backend", "be", "services")
	inquiry := f.comp("web-frontend", "fe", "features/insuranceInquiry")
	f.http(inquiry, routes, 2)
	carInsurance := f.comp("web-frontend", "fe", "features/carInsuranceQuotes")
	wantAreas(t, f.run(), map[string]string{
		routes.ID: "insurance repo", services.ID: "insurance repo", inquiry.ID: "insurance token", carInsurance.ID: "-",
	})
}

// A confirmed area keeps its id and name, a pinned component stays where a
// person put it, and a token in one repository makes no area.
func TestAreaKeepsPeoplesDecisions(t *testing.T) {
	f := newAreaFix()
	f.kept.areas["area_people"] = keptArea{id: "area_people", name: "payment", confirmed: true}
	f.kept.areas["area_desk"] = keptArea{id: "area_desk", name: "결제", confirmed: true}
	payBE := f.comp("api", "be", "payment")
	payFE := f.comp("web", "fe", "views/payment")
	pinned := f.comp("web", "fe", "views/paymentSettings")
	f.kept.pins[pinned.ID] = "area_desk"
	single := f.comp("api", "be", "reservation")
	f.comp("api", "be", "reservationHistory")
	got := f.run()
	wantAreas(t, got, map[string]string{payBE.ID: "payment token", payFE.ID: "payment token", pinned.ID: "결제 pin", single.ID: "-"})
	if payBE.AreaID != "area_people" {
		t.Errorf("token area should reuse the confirmed area's id, got %s", payBE.AreaID)
	}
}

// One full-stack repository (Next.js: app/(main)/websites · app/api/websites)
// is evidence for itself when a screen folder and an API folder share the
// word; a word only screens (settings) or only APIs (users) have is not.
func TestAreaFullStackRepo(t *testing.T) {
	f := newAreaFix()
	page := f.comp("umami", "fe", "app/(main)/websites")
	api := f.comp("umami", "be", "app/api/websites", "/api/websites", "/api/websites/:id")
	settings := f.comp("umami", "fe", "app/(main)/settings")
	users := f.comp("umami", "be", "app/api/users", "/api/users", "/api/users/:id")
	usersAdmin := f.comp("umami", "be", "lib/users")
	hooks := f.comp("umami", "fe", "components/hooks")
	f.http(hooks, api, 5)
	wantAreas(t, f.run(), map[string]string{
		page.ID: "website token", api.ID: "website token", hooks.ID: "website http",
		settings.ID: "-", users.ID: "-", usersAdmin.ID: "-",
	})
}

// A word naming most repositories is the organisation, not an area.
func TestAreaIgnoresOrganisationPrefix(t *testing.T) {
	f := newAreaFix()
	web := f.comp("acme-web", "fe", "views/home")
	api := f.comp("acme-api", "be", "lib")
	wantAreas(t, f.run(), map[string]string{web.ID: "-", api.ID: "-"})
}

// A noise component a person pinned takes its pin without being evidence,
// and a pinned area renamed since keeps its id when its token comes back.
func TestAreaPinsNoiseAndRenamedArea(t *testing.T) {
	f := newAreaFix()
	payID := stableID("area", "payment")
	f.kept.areas[payID] = keptArea{id: payID, name: "결제", confirmed: true}
	payBE := f.comp("api", "be", "payment")
	payFE := f.comp("web", "fe", "views/payment")
	pinnedFE := f.comp("web", "fe", "views/paymentForm")
	f.kept.pins[pinnedFE.ID] = payID
	noise := &Component{ID: "api:test/reservation", SourceID: "api", Source: "api", Name: "test/reservation", Kind: KindDir, Role: "be",
		Paths: []string{"test/reservation"}, Files: 3}
	f.pinOnly = append(f.pinOnly, noise)
	f.kept.pins[noise.ID] = payID
	areas := f.run()
	wantAreas(t, areas, map[string]string{payBE.ID: "결제 token", payFE.ID: "결제 token", pinnedFE.ID: "결제 pin"})
	if noise.AreaID != payID || noise.AreaBasis != BasisPin {
		t.Errorf("noise pin: %q %q", noise.AreaID, noise.AreaBasis)
	}
}
