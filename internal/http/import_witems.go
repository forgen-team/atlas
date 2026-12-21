//go:build witems

package httpapi

import (
	"net/http"

	"github.com/go-chi/chi/v5"
)

func init() { mountImport = importRoutes }

// importRoutes mounts the Witems app's Import handler (internal/witems):
// the Mac's uploads (/collect/…, link token), what was received (/import…),
// the link token (/collector-token), the collection plan (/collection…) and
// the 영향 분석 요청 the Mac answers (/impact-requests…).
func importRoutes(r chi.Router, h http.Handler) {
	r.Handle("/import", h)
	r.Handle("/import/*", h)
	r.Handle("/collect/*", h)
	r.Handle("/collector-token", h)
	r.Handle("/collection", h)
	r.Handle("/collection/*", h)
	r.Handle("/impact-requests", h)
	r.Handle("/impact-requests/*", h)
}
