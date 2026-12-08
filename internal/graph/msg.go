package graph

import "github.com/forgen-team/atlas/internal/i18n"

// Map words made at read time, in the server's language (i18n.Current).
// Component names, rules and claim sentences are stored by the graph job and
// read by the narration prompts, so they are not translated.
func init() {
	i18n.Register(map[string]i18n.Msg{
		"srv.graph.no_area": {En: "(No area)", Ko: "(영역 없음)"},
	})
}
