package main

import (
	"context"
	"io"
	"sort"
	"strings"

	"github.com/forgen-team/atlas/internal/i18n"
	"github.com/forgen-team/atlas/internal/jobs"
	"github.com/forgen-team/atlas/internal/workspace"
)

// Each cli_*.go registers its own subcommands and job kinds from init(), so
// adding a feature never edits cli.go (it used to conflict on every merge).

// cliFunc runs one subcommand; args excludes the command name itself.
type cliFunc func(ctx context.Context, m *workspace.Manager, args []string, out io.Writer) error

type cliCommand struct {
	usage string // lines shown in the usage text, already indented: an i18n key, or a plain text
	run   cliFunc
}

var cliCommands = map[string]cliCommand{}

// registerCLI adds a subcommand. Registering a name twice is a programming error.
func registerCLI(name, usage string, run cliFunc) {
	if _, dup := cliCommands[name]; dup {
		panic("atlas: CLI command registered twice: " + name)
	}
	cliCommands[name] = cliCommand{usage: usage, run: run}
}

// jobFactories build job handlers; some need the data folder (secrets).
var jobFactories = map[string]func(dataDir string) jobs.Handler{}

// registerJob adds a job kind run by every opened workspace.
func registerJob(kind string, factory func(dataDir string) jobs.Handler) {
	if _, dup := jobFactories[kind]; dup {
		panic("atlas: job kind registered twice: " + kind)
	}
	jobFactories[kind] = factory
}

// staticJob adapts a handler that does not need the data folder.
func staticJob(h jobs.Handler) func(string) jobs.Handler {
	return func(string) jobs.Handler { return h }
}

// jobHandlers are the job kinds this build runs.
func jobHandlers(dataDir string) map[string]jobs.Handler {
	out := make(map[string]jobs.Handler, len(jobFactories))
	for kind, f := range jobFactories {
		out[kind] = f(dataDir)
	}
	return out
}

func isCLI(args []string) bool {
	if len(args) == 0 {
		return false
	}
	_, ok := cliCommands[args[0]]
	return ok
}

// listHidden are commands the list of all commands leaves out (development
// tools); `atlas dev -h` still shows their own usage.
var listHidden = map[string]bool{"dev": true}

// usageOwner: a command with no usage of its own is documented under another one.
var usageOwner = map[string]string{"pull": "source"}

// noWorkspace are the commands whose usage does not take a <workspace>, so the
// footer must not explain one (oss-r5 S5).
var noWorkspace = map[string]bool{"init": true, "ws": true, "mcp": true, "version": true}

// usageText lists every registered command, sorted by name.
func usageText() string {
	names := make([]string, 0, len(cliCommands))
	for n := range cliCommands {
		names = append(names, n)
	}
	sort.Strings(names)
	var b strings.Builder
	b.WriteString(i18n.T("usage.header") + "\n")
	for _, n := range names {
		if cliCommands[n].usage == "" || listHidden[n] {
			continue // documented by another command's usage (e.g. pull under source)
		}
		b.WriteString(strings.TrimRight(i18n.T(cliCommands[n].usage), "\n")) // a key, or a plain text
		b.WriteByte('\n')
	}
	b.WriteString(i18n.T("usage.footer"))
	return b.String()
}

// commandUsage is the usage of one command (its own lines and the footer), for
// `atlas <command> -h` and a wrong call — not the whole list (oss-r4 S1). A
// command documented under another one shows that one's usage.
func commandUsage(name string) string {
	if owner, ok := usageOwner[name]; ok {
		name = owner
	}
	c, ok := cliCommands[name]
	if !ok || c.usage == "" {
		return usageText()
	}
	footer := i18n.T("usage.footer")
	if noWorkspace[name] {
		footer = i18n.T("usage.footer_lang")
	}
	return i18n.T("usage.header") + "\n" + strings.TrimRight(i18n.T(c.usage), "\n") + "\n" + footer + "\n" + i18n.T("usage.all")
}

// wrongCall is the message for a call with missing or wrong arguments: one
// line and where the usage is, not the usage itself (oss-r5 S5).
func wrongCall(name string) string {
	return i18n.T("usage.wrong", name, name)
}
