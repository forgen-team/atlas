package httpapi

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/http"
	"slices"
	"time"

	"github.com/go-chi/chi/v5"

	"github.com/forgen-team/atlas/internal/ask"
	"github.com/forgen-team/atlas/internal/cards"
	"github.com/forgen-team/atlas/internal/egress"
	"github.com/forgen-team/atlas/internal/jsonx"
	"github.com/forgen-team/atlas/internal/secrets"
	"github.com/forgen-team/atlas/internal/workspace"
)

// askPing keeps the stream alive behind proxies (nginx drops idle responses
// after 60 s; design §9.5 pings every 15 s). A variable so tests can shorten it.
var askPing = 15 * time.Second

// askClient builds the model client of a question (a variable for tests,
// like journeyClient).
var askClient = func(db *sql.DB, store *secrets.Store) *egress.Client { return egress.New(db, store) }

// askRoutes mounts the question API under /v1/workspaces/{ws}:
//
//	POST   /ask                          SSE: status, pack, status, delta…, verified, done (ping every 15 s; error on failure)
//	GET    /ask/threads                  conversations, most recent first
//	GET    /ask/threads/{id}             a conversation with its turns
//	DELETE /ask/threads/{id}             delete it (turns and prediction records)
//	GET    /ask/threads/{id}/export      ?format=md
//	POST   /ask/turns/{id}/save-card     {kind?} the verified claims as a narrated card
func askRoutes(r chi.Router, m *workspace.Manager) {
	r.Post("/ask", withWorkspace(m, postAsk))
	r.Get("/ask/examples", withWorkspace(m, func(w http.ResponseWriter, req *http.Request, ws *workspace.Workspace) {
		ex, err := ask.ExamplesFor(req.Context(), ws.DB())
		respond(w, http.StatusOK, ex, err)
	}))
	r.Get("/ask/threads", withWorkspace(m, func(w http.ResponseWriter, req *http.Request, ws *workspace.Workspace) {
		list, err := ask.ListThreads(req.Context(), ws.DB(), ws.ID)
		respond(w, http.StatusOK, map[string]any{"threads": list}, err)
	}))
	r.Get("/ask/threads/{id}", withWorkspace(m, func(w http.ResponseWriter, req *http.Request, ws *workspace.Workspace) {
		t, err := ask.GetThread(req.Context(), ws.DB(), ws.ID, chi.URLParam(req, "id"))
		askRespond(w, http.StatusOK, t, err)
	}))
	r.Delete("/ask/threads/{id}", withWorkspace(m, func(w http.ResponseWriter, req *http.Request, ws *workspace.Workspace) {
		if err := ask.DeleteThread(req.Context(), ws.DB(), ws.ID, chi.URLParam(req, "id")); err != nil {
			askRespond(w, 0, nil, err)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	}))
	r.Get("/ask/threads/{id}/export", withWorkspace(m, exportThread))
	r.Post("/ask/turns/{id}/save-card", withWorkspace(m, saveTurnCard))
}

// askRespond maps ask errors: not found 404, bad input 400, already saved / nothing to save / already being asked again 409.
func askRespond(w http.ResponseWriter, status int, body any, err error) {
	switch {
	case errors.Is(err, ask.ErrNotFound):
		writeError(w, http.StatusNotFound, err)
	case errors.Is(err, ask.ErrInvalid):
		writeError(w, http.StatusBadRequest, err)
	case errors.Is(err, ask.ErrAlreadySaved), errors.Is(err, ask.ErrNothingToSave), errors.Is(err, ask.ErrRetrying):
		writeError(w, http.StatusConflict, err)
	default:
		respond(w, status, body, err)
	}
}

type askBody struct {
	ThreadID   string `json:"threadId"`
	Question   string `json:"question"`
	Prediction string `json:"prediction"`
	NoLLM      bool   `json:"noLlm"`
	// RetryOf is a failed turn of the thread this question asks again.
	RetryOf string `json:"retryOf"`
}

func postAsk(w http.ResponseWriter, req *http.Request, ws *workspace.Workspace) {
	var body askBody
	if !decode(w, req, &body) {
		return
	}
	flusher, ok := w.(http.Flusher)
	if !ok {
		writeError(w, http.StatusInternalServerError, errors.New("streaming is not supported"))
		return
	}
	store, err := llmSecrets(ws.DB())
	if err != nil {
		respond(w, 0, nil, err)
		return
	}
	engine := ask.Engine{DB: ws.DB(), WorkspaceID: ws.ID, LLM: askClient(ws.DB(), store)}
	in := ask.Input{ThreadID: body.ThreadID, Question: body.Question, Prediction: body.Prediction, NoLLM: body.NoLLM, Retry: body.RetryOf}
	stream(w, flusher, req.Context(), func(ctx context.Context, emit func(ask.Event)) (ask.Turn, error) {
		return engine.Ask(ctx, in, emit)
	})
}

// stream runs ask in the background and writes its events as SSE, with a
// ping while it is quiet. Input errors before any event become a plain
// HTTP error; later errors an "error" event. "done" always ends the stream.
func stream(w http.ResponseWriter, flusher http.Flusher, ctx context.Context, run func(context.Context, func(ask.Event)) (ask.Turn, error)) {
	events := make(chan ask.Event)
	type result struct {
		turn ask.Turn
		err  error
	}
	done := make(chan result, 1)
	go func() {
		t, err := run(ctx, func(e ask.Event) {
			select {
			case events <- e:
			case <-ctx.Done():
			}
		})
		done <- result{t, err}
	}()
	ping := time.NewTicker(askPing)
	defer ping.Stop()
	started := false
	for {
		select {
		case e := <-events:
			if !started {
				startSSE(w)
				started = true
			}
			writeEvent(w, flusher, e.Type, e.Data)
		case <-ping.C:
			if started {
				writeEvent(w, flusher, "ping", map[string]string{"at": time.Now().UTC().Format(time.RFC3339)})
			}
		case r := <-done:
			finish(w, flusher, started, r.turn, r.err)
			return
		case <-ctx.Done():
			return
		}
	}
}

func startSSE(w http.ResponseWriter) {
	h := w.Header()
	h.Set("Content-Type", "text/event-stream; charset=utf-8")
	h.Set("Cache-Control", "no-store")
	h.Set("X-Accel-Buffering", "no") // nginx: do not buffer the stream
	w.WriteHeader(http.StatusOK)
}

func finish(w http.ResponseWriter, flusher http.Flusher, started bool, t ask.Turn, err error) {
	if !started {
		askRespond(w, 0, nil, err) // failed before the first event: a plain error response
		return
	}
	if err != nil {
		code, _ := llmErrorCode(err)
		writeEvent(w, flusher, "error", map[string]string{"code": code, "message": llmErrorMessage(code, err)})
	}
	writeEvent(w, flusher, "done", map[string]string{"threadId": t.ThreadID, "turnId": t.ID})
}

func writeEvent(w http.ResponseWriter, flusher http.Flusher, name string, data any) {
	b, err := json.Marshal(jsonx.EmptySlices(data))
	if err != nil {
		log.Printf("api: ask event %s: %v", name, err)
		b = []byte(`{}`)
	}
	if _, err := fmt.Fprintf(w, "event: %s\ndata: %s\n\n", name, b); err != nil {
		log.Printf("api: ask stream write: %v", err)
		return
	}
	flusher.Flush()
}

func exportThread(w http.ResponseWriter, req *http.Request, ws *workspace.Workspace) {
	if f := req.URL.Query().Get("format"); f != "" && f != "md" {
		writeError(w, http.StatusBadRequest, errors.New("format must be md"))
		return
	}
	t, err := ask.GetThread(req.Context(), ws.DB(), ws.ID, chi.URLParam(req, "id"))
	if err != nil {
		askRespond(w, 0, nil, err)
		return
	}
	w.Header().Set("Content-Type", "text/markdown; charset=utf-8")
	w.Header().Set("Content-Disposition", `attachment; filename="atlas-ask-`+t.ID+`.md"`)
	w.Header().Set("Cache-Control", "no-store")
	if _, err := w.Write([]byte(ask.Markdown(t))); err != nil {
		log.Printf("api: ask export: %v", err)
	}
}

func saveTurnCard(w http.ResponseWriter, req *http.Request, ws *workspace.Workspace) {
	var body struct {
		Kind string `json:"kind"`
	}
	if req.ContentLength != 0 && !decode(w, req, &body) {
		return
	}
	if body.Kind != "" && (body.Kind == "question" || !slices.Contains(cards.Kinds, body.Kind)) {
		writeError(w, http.StatusBadRequest, fmt.Errorf("unknown card kind %q", body.Kind))
		return
	}
	created, err := ask.SaveCard(req.Context(), ws.DB(), ws.ID, chi.URLParam(req, "id"), body.Kind)
	askRespond(w, http.StatusCreated, created, err)
}
