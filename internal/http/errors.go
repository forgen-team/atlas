package httpapi

import (
	"errors"
	"net/http"

	"github.com/forgen-team/atlas/internal/collectnow"
	"github.com/forgen-team/atlas/internal/eval"
	"github.com/forgen-team/atlas/internal/filerole"
	"github.com/forgen-team/atlas/internal/graph"
	"github.com/forgen-team/atlas/internal/workspace"
)

// Every error response has one shape (docs/API-ERRORS.md):
//
//	{"error": {"code": "NOT_FOUND", "message": "workspace not found"}}
//
// code is the contract (the UI translates it, with the optional "params" such
// as {"path": "…"}); message is English for developers and logs. A few codes still carry a Korean message that the UI
// shows as is (impact BAD_INPUT, INVALID_SETTINGS, INVALID_PLAN — listed in the doc).

// Codes chosen by status when nothing more specific is known.
const (
	CodeBadRequest      = "BAD_REQUEST"
	CodeInvalidBody     = "INVALID_BODY"
	CodeForbidden       = "FORBIDDEN"
	CodeNotFound        = "NOT_FOUND"
	CodeConflict        = "CONFLICT"
	CodePayloadTooLarge = "PAYLOAD_TOO_LARGE"
	CodeUnprocessable   = "UNPROCESSABLE"
	CodeUpstreamFailed  = "UPSTREAM_FAILED"
	CodeInternal        = "INTERNAL"
	CodeUnavailable     = "UNAVAILABLE"
)

// Codes of failures a person causes when adding a source (docs/API-ERRORS.md).
const (
	CodeNotGitRepo  = "NOT_GIT_REPO"  // params.path
	CodeEnvVarEmpty = "ENV_VAR_EMPTY" // params.name
	CodeLLMDisabled = "LLM_DISABLED"
)

// codeError is an error with its own code (apiError).
type codeError struct {
	code, message string
	params        map[string]string // values the screen puts in its sentence (error.params)
}

func (e *codeError) Error() string { return e.message }

// apiError makes an error answered with this code and English message.
func apiError(code, message string) error { return &codeError{code: code, message: message} }

// apiErrorParams is apiError plus params ({"path": "…"}): the screen builds its
// sentence from code and params, so the message stays English for logs.
func apiErrorParams(code, message string, params map[string]string) error {
	return &codeError{code: code, message: message, params: params}
}

// knownError gives a domain error its code; a non-empty message replaces the
// domain text (which is Korean for the CLI) with the English one.
type knownError struct {
	err           error
	code, message string
}

// knownErrors are the domain errors of this build; build-tagged files add
// their own from init (fullsync.go, export.go).
var knownErrors = []knownError{
	{workspace.ErrNotFound, "WORKSPACE_NOT_FOUND", ""},
	{collectnow.ErrBusy, "COLLECT_BUSY", "a collection is already running for this workspace"},
	{filerole.ErrBadSettings, "INVALID_SETTINGS", ""}, // message names the bad path or role (Korean, docs/API-ERRORS.md)
	{graph.ErrCoreFull, "CORE_FLOW_FULL", "the core flow holds at most 10 areas"},
	{eval.ErrNeedsLLM, "LLM_REQUIRED", "set an LLM provider and the consent to send data out in settings first"},
}

// statusCodes name an error by its status when it has no code of its own.
var statusCodes = map[int]string{
	http.StatusBadRequest:            CodeBadRequest,
	http.StatusForbidden:             CodeForbidden,
	http.StatusNotFound:              CodeNotFound,
	http.StatusConflict:              CodeConflict,
	http.StatusRequestEntityTooLarge: CodePayloadTooLarge,
	http.StatusUnprocessableEntity:   CodeUnprocessable,
	http.StatusBadGateway:            CodeUpstreamFailed,
	http.StatusServiceUnavailable:    CodeUnavailable,
}

// describe picks the code and message of an error answered with status.
func describe(status int, err error) (code, message string) {
	var ce *codeError
	if errors.As(err, &ce) {
		return ce.code, ce.message
	}
	for _, k := range knownErrors {
		if errors.Is(err, k.err) {
			if k.message != "" {
				return k.code, k.message
			}
			return k.code, err.Error()
		}
	}
	if c, ok := statusCodes[status]; ok {
		return c, err.Error()
	}
	if status >= 500 {
		return CodeInternal, err.Error()
	}
	return CodeBadRequest, err.Error()
}

// writeError answers {"error": {code, message}}.
func writeError(w http.ResponseWriter, status int, err error) {
	code, message := describe(status, err)
	var ce *codeError
	if errors.As(err, &ce) && len(ce.params) > 0 {
		writeJSON(w, status, map[string]any{"error": map[string]any{"code": code, "message": message, "params": ce.params}})
		return
	}
	writeErrorBody(w, status, code, message, nil)
}

// writeErrorBody answers {"error": {code, message}} plus extra top-level
// fields (eval import "lines", consent "preview").
func writeErrorBody(w http.ResponseWriter, status int, code, message string, extra map[string]any) {
	body := map[string]any{"error": map[string]string{"code": code, "message": message}}
	for k, v := range extra {
		body[k] = v
	}
	writeJSON(w, status, body)
}
