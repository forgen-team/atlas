package httpapi

import (
	"errors"
	"net/http"

	"github.com/go-chi/chi/v5"

	"github.com/forgen-team/atlas/internal/cards"
	"github.com/forgen-team/atlas/internal/review"
	"github.com/forgen-team/atlas/internal/workspace"
)

// cardDetail is a card with the business-word title the review queue and
// 오늘 show for it (review.Headline: summary → message → PlainTitle), so the
// card detail head says the same sentence.
type cardDetail struct {
	cards.Card
	Headline     string `json:"headline"`
	HeadlineFrom string `json:"headlineFrom"`
}

// listCard is a list row: a code-path system card and a question card also
// carry the shown title (review.PlainTitle: "mobile › shared", the comment
// tag once), so a row does not wrap a raw path. Other kinds list as before.
type listCard struct {
	cards.Card
	Headline string `json:"headline,omitempty"`
}

func listRows(list []cards.Card) []listCard {
	out := make([]listCard, 0, len(list))
	for _, c := range list {
		row := listCard{Card: c}
		if c.Kind == "system" || c.Kind == "question" {
			if h := review.PlainTitle(c.Kind, c.Title); h != c.Title {
				row.Headline = h
			}
		}
		out = append(out, row)
	}
	return out
}

// cardRoutes mounts the card API under /v1/workspaces/{ws}.
func cardRoutes(r chi.Router, m *workspace.Manager) {
	r.Get("/cards", withWorkspace(m, func(w http.ResponseWriter, req *http.Request, ws *workspace.Workspace) {
		q := req.URL.Query()
		list, err := cards.List(req.Context(), ws.DB(), cards.Filter{Kind: q.Get("kind"), Status: q.Get("status"), Q: q.Get("q"), ByScore: q.Get("kind") == "policy"})
		respond(w, http.StatusOK, map[string]any{"cards": listRows(list)}, err)
	}))
	r.Get("/cards/{id}", withWorkspace(m, func(w http.ResponseWriter, req *http.Request, ws *workspace.Workspace) {
		card, err := cards.Get(req.Context(), ws.DB(), chi.URLParam(req, "id"))
		if errors.Is(err, cards.ErrNotFound) {
			writeError(w, http.StatusNotFound, err)
			return
		}
		out := cardDetail{Card: card}
		if err == nil {
			out.Headline, out.HeadlineFrom = review.Headline(card)
		}
		respond(w, http.StatusOK, out, err)
	}))
	r.Post("/claims/{id}/review", withWorkspace(m, reviewClaim))
	r.Post("/claims/{id}/evidence/{evId}/detach", withWorkspace(m, detachEvidence))
	r.Delete("/claims/{id}/evidence/{evId}/detach", withWorkspace(m, detachEvidence))
	r.Post("/cards/{id}/answer", withWorkspace(m, answerQuestion))
}

// answerQuestion: {"answer":"…","who":"…"} on a question card → the answer is kept on the
// question and saved as a confirmed tacit card (물어볼 것 › 답 붙여넣기 › 암묵지 카드로 저장).
func answerQuestion(w http.ResponseWriter, req *http.Request, ws *workspace.Workspace) {
	var body struct {
		Answer string `json:"answer"`
		Who    string `json:"who"`
	}
	if !decode(w, req, &body) {
		return
	}
	out, err := cards.AnswerQuestion(req.Context(), ws.DB(), chi.URLParam(req, "id"), body.Answer, body.Who)
	switch {
	case errors.Is(err, cards.ErrNotFound):
		writeError(w, http.StatusNotFound, err)
	case errors.Is(err, cards.ErrAnswered):
		writeError(w, http.StatusConflict, err)
	case errors.Is(err, cards.ErrInvalid):
		writeError(w, http.StatusBadRequest, err)
	default:
		respond(w, http.StatusCreated, out, err)
	}
}

// reviewClaim: {"verdict":"confirmed|rejected|asked|unsure|undo","note":"…","text":"…"}. undo takes back the
// last verdict. text (confirmed only) is 고쳐서 승인: the claim's sentence becomes text; undo puts the original back.
func reviewClaim(w http.ResponseWriter, req *http.Request, ws *workspace.Workspace) {
	var body struct {
		Verdict string `json:"verdict"`
		Note    string `json:"note"`
		Text    string `json:"text"`
	}
	if !decode(w, req, &body) {
		return
	}
	claim, err := cards.ReviewFixed(req.Context(), ws.DB(), chi.URLParam(req, "id"), body.Verdict, body.Note, body.Text)
	var bad cards.ErrTransition
	switch {
	case errors.Is(err, cards.ErrNotFound):
		writeError(w, http.StatusNotFound, err)
	case errors.As(err, &bad), errors.Is(err, cards.ErrNoUndo):
		writeError(w, http.StatusConflict, err)
	case errors.Is(err, cards.ErrInvalid):
		writeError(w, http.StatusBadRequest, err)
	default:
		respond(w, http.StatusOK, claim, err)
	}
}

// detachEvidence: POST takes the evidence off the claim (근거 떼기, atlas.md §9-5 — the claim stays, a conflict
// that evidence caused is gone), DELETE puts it back (되돌리기). The claim's last evidence stays (409).
func detachEvidence(w http.ResponseWriter, req *http.Request, ws *workspace.Workspace) {
	claimID, evID := chi.URLParam(req, "id"), chi.URLParam(req, "evId")
	var claim cards.Claim
	var err error
	if req.Method == http.MethodDelete {
		claim, err = cards.UndoDetach(req.Context(), ws.DB(), claimID, evID)
	} else {
		claim, err = cards.DetachEvidence(req.Context(), ws.DB(), claimID, evID)
	}
	switch {
	case errors.Is(err, cards.ErrNotFound):
		writeError(w, http.StatusNotFound, err)
	case errors.Is(err, cards.ErrLastEvidence), errors.Is(err, cards.ErrNoUndo):
		writeError(w, http.StatusConflict, err)
	default:
		respond(w, http.StatusOK, claim, err)
	}
}
