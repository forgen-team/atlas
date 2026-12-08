package impact

import (
	"context"
	"database/sql"

	"github.com/forgen-team/atlas/internal/filerole"
)

// hideNoise moves the noise out of the main lists (DESIGN §12.1 "노이즈
// 빼기") into Hidden / HiddenCoupled:
//   - generated files, excluded paths and doc/config repositories leave
//     every list and the ranking;
//   - tests leave the reached and used lists (the walk's "호출·의존" stays
//     code) but stay in Tests, in Related (test pairs, "함께 볼 곳") and in
//     Coupled — and so in the ranking, which reads Tests too: a change's
//     tests are usually changed with it [실측: shop-r2 PR 398개, 빼면
//     recall@20 37.7% → 29.3%].
//
// Seeds always stay.
func hideNoise(ctx context.Context, db *sql.DB, g *Graph) error {
	nf, err := filerole.LoadFilter(ctx, db)
	if err != nil {
		return err
	}
	reason := func(n Node) string { return nf.Code(n.SourceID, n.Path) }
	notTest := func(n Node) bool { r := reason(n); return r != "" && r != filerole.ReasonTest }
	noisy := func(n Node) bool { return reason(n) != "" }
	g.Related = g.split(g.Related, notTest)
	coupled := make([]Coupled, 0, len(g.Coupled)) // never nil: the screen reads coupled.length
	for _, c := range g.Coupled {
		if r := nf.Code(c.SourceID, c.Path); r != "" && r != filerole.ReasonTest {
			g.HiddenCoupled = append(g.HiddenCoupled, c)
			continue
		}
		coupled = append(coupled, c)
	}
	g.Coupled = coupled
	g.Nodes, g.More, g.Uses = g.split(g.Nodes, noisy), g.split(g.More, noisy), g.split(g.Uses, noisy)
	return nil
}

// split returns the nodes out of noise (a new slice) and appends the rest to g.Hidden.
func (g *Graph) split(list []Node, noise func(Node) bool) []Node {
	out := []Node{}
	for _, n := range list {
		if noise(n) {
			g.Hidden = append(g.Hidden, n)
			continue
		}
		out = append(out, n)
	}
	return out
}
