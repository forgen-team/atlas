// Package egresstest sets a workspace up to send through a fake claude CLI,
// for tests that must prove nothing is sent.
package egresstest

import (
	"context"
	"database/sql"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/forgen-team/atlas/internal/egress"
	"github.com/forgen-team/atlas/internal/llm"
)

const cliOK = `{"type":"result","subtype":"success","is_error":false,"result":"{}","total_cost_usd":0.001,` +
	`"usage":{"input_tokens":7,"output_tokens":3},"modelUsage":{"claude-haiku-5-5":{}}}`

// Claude is a stand-in `claude` executable that counts its runs.
type Claude struct {
	Bin string
	log string
}

// NewClaude writes the stand-in. Every run (a model call or `auth status`)
// appends one line to its log.
func NewClaude(t testing.TB) *Claude {
	t.Helper()
	dir := t.TempDir()
	c := &Claude{Bin: filepath.Join(dir, "claude"), log: filepath.Join(dir, "runs.txt")}
	script := "#!/bin/sh\necho \"$1\" >> '" + c.log + "'\ncat > /dev/null\necho '" + cliOK + "'\n"
	if err := os.WriteFile(c.Bin, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	return c
}

// Runs is how many times the stand-in was started.
func (c *Claude) Runs() int {
	b, err := os.ReadFile(c.log)
	if err != nil {
		return 0
	}
	return strings.Count(string(b), "\n")
}

// UseClaudeCLI stores provider claudecli with consent (as the settings
// screen would) and returns a client whose claude binary is c.
func (c *Claude) UseClaudeCLI(t testing.TB, db *sql.DB) *egress.Client {
	t.Helper()
	ctx := context.Background()
	s := egress.Defaults()
	s.Provider = llm.ProviderClaudeCLI
	if err := egress.Save(ctx, db, s); err != nil {
		t.Fatal(err)
	}
	if _, err := egress.Give(ctx, db, "tester", time.Now()); err != nil {
		t.Fatal(err)
	}
	return &egress.Client{DB: db, Base: c.Base(t)}
}

// Base is the machine-level config that reaches c.
func (c *Claude) Base(t testing.TB) llm.Config {
	return llm.Config{ClaudeBin: c.Bin, TempBase: filepath.Join(t.TempDir(), "tmp"), RetryDelay: time.Millisecond}
}
