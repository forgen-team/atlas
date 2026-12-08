package main

import (
	"os"
	"strings"

	"github.com/forgen-team/atlas/internal/i18n"
	"github.com/forgen-team/atlas/internal/outlang"
)

// langFlag finds the global --lang value before the flags are defined (their
// help text is already in the chosen language). Only the part before the
// subcommand is read, like --data-dir: `atlas --lang ko init ~/repo`.
func langFlag(args []string) string {
	for i := 0; i < len(args); i++ {
		a := args[i]
		if _, cmd := cliCommands[a]; cmd || a == "mcp" || a == "--" {
			return "" // the subcommand: its own flags follow
		}
		if !strings.HasPrefix(a, "-") {
			continue // a global flag's value (--data-dir DIR)
		}
		name, value, hasValue := strings.Cut(strings.TrimLeft(a, "-"), "=")
		if name != "lang" {
			continue
		}
		if hasValue {
			return value
		}
		if i+1 < len(args) {
			return args[i+1]
		}
	}
	return ""
}

// setLang applies --lang, ATLAS_LANG, then the locale (i18n.Resolve).
func setLang(args []string) {
	l := i18n.Resolve(langFlag(args), os.Getenv)
	i18n.SetLang(l)
	if l == i18n.Korean {
		outlang.NewWorkspace = outlang.KO // a new workspace writes AI output in the CLI's language
	}
}
