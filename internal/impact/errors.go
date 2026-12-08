package impact

import (
	"strings"

	"github.com/forgen-team/atlas/internal/i18n"
)

// Error codes of a failed run (Run.ErrorCode) and of a refused request. The
// screen shows ErrorMessage — one plain line in the server's language — and picks the way
// forward from the code; Run.Error keeps the raw text for logs and the CLI.
const (
	CodeNoExtract = "NO_EXTRACT"     // nothing extracted yet: collect, then analyse again
	CodeBadInput  = "BAD_INPUT"      // the input does not resolve; the message says why
	CodeFailed    = "ANALYZE_FAILED" // anything else (database, git, timeout)
)

// DescribeError turns a stored run error into its code and the line shown to
// the user (both "" for no error). A bad input keeps its own stored sentence
// without the raw detail that follows it on later lines (git output).
func DescribeError(raw string) (code, message string) {
	switch {
	case raw == "":
		return "", ""
	case strings.HasPrefix(raw, ErrNoSnapshot.Error()):
		return CodeNoExtract, i18n.T("srv.impact.no_extract")
	case strings.HasPrefix(raw, ErrBadInput.Error()+": "):
		msg, _, _ := strings.Cut(strings.TrimPrefix(raw, ErrBadInput.Error()+": "), "\n")
		return CodeBadInput, msg
	}
	return CodeFailed, i18n.T("srv.impact.failed")
}

// describe fills ErrorCode and ErrorMessage from Error.
func (r *Run) describe() {
	r.ErrorCode, r.ErrorMessage = DescribeError(r.Error)
}
