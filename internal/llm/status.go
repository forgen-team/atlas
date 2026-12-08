package llm

import (
	"context"
	"encoding/json"
	"github.com/forgen-team/atlas/internal/i18n"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
)

// CLIStatus is what the settings screen shows about the local Claude CLI. It
// never carries the account e-mail, organisation or any token.
type CLIStatus struct {
	Installed    bool   `json:"installed"`
	Path         string `json:"path,omitempty"`
	Version      string `json:"version,omitempty"`
	LoggedIn     bool   `json:"loggedIn"`
	AuthMethod   string `json:"authMethod,omitempty"`   // e.g. claude.ai
	Subscription string `json:"subscription,omitempty"` // e.g. max, pro
	Error        string `json:"error,omitempty"`
	// ErrorCode names the kind of Error so a screen can word it in its own
	// language: not_found, unreadable or signed_out (CLIErr*).
	ErrorCode string `json:"errorCode,omitempty"`
}

// CLIStatus.ErrorCode values.
const (
	CLIErrNotFound   = "not_found"
	CLIErrUnreadable = "unreadable"
	CLIErrSignedOut  = "signed_out"
)

// CheckClaudeCLI finds the claude executable (explicit bin, PATH, usual
// install places) and asks `claude auth status` whether it is logged in.
// It sends nothing to a model.
func CheckClaudeCLI(ctx context.Context, bin string) CLIStatus {
	path := resolveClaudeBin(bin)
	if path == "" {
		return CLIStatus{Error: i18n.T("srv.llm.cli_missing"), ErrorCode: CLIErrNotFound}
	}
	st := CLIStatus{Installed: true, Path: path}
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	if out, err := cliOutput(ctx, path, "--version"); err == nil {
		st.Version = strings.TrimSpace(out)
	}
	out, err := cliOutput(ctx, path, "auth", "status")
	if err != nil && strings.TrimSpace(out) == "" {
		st.Error, st.ErrorCode = i18n.T("srv.llm.cli_unreadable", truncateRunes(err.Error(), 200)), CLIErrUnreadable
		return st
	}
	var auth struct {
		LoggedIn         bool   `json:"loggedIn"`
		AuthMethod       string `json:"authMethod"`
		SubscriptionType string `json:"subscriptionType"`
	}
	if jerr := json.Unmarshal([]byte(strings.TrimSpace(out)), &auth); jerr != nil {
		st.Error, st.ErrorCode = i18n.T("srv.llm.cli_badjson"), CLIErrUnreadable
		return st
	}
	st.LoggedIn, st.AuthMethod, st.Subscription = auth.LoggedIn, auth.AuthMethod, auth.SubscriptionType
	if !st.LoggedIn {
		st.Error, st.ErrorCode = i18n.T("srv.llm.cli_signed_out"), CLIErrSignedOut
	}
	return st
}

func cliOutput(ctx context.Context, bin string, args ...string) (string, error) {
	cmd := exec.CommandContext(ctx, bin, args...)
	cmd.Env = childEnv(filepath.Dir(bin))
	out, err := cmd.Output()
	return string(out), err
}

// EstimateCostUSD is the API-equivalent cost of a call with the given token
// counts, from the price table (DESIGN §6.5, [추정]).
func (c Config) EstimateCostUSD(model string, inputTokens, outputTokens int) float64 {
	return c.cost(model, inputTokens, outputTokens, 0)
}

// ProviderFor is the provider name configured for point p (none when unset).
func (c Config) ProviderFor(p Point) string { return c.providerFor(p) }
