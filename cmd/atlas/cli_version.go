package main

import (
	"context"
	"fmt"
	"io"

	"github.com/forgen-team/atlas/internal/workspace"
)

// `atlas version` prints the same line as `atlas -version` (oss-r6 S12). It
// takes no arguments and never opens atlas.db.
func init() {
	registerCLI("version", "usage.version", func(_ context.Context, _ *workspace.Manager, args []string, out io.Writer) error {
		if len(args) > 0 {
			return errUsage
		}
		_, err := fmt.Fprintln(out, versionLine())
		return err
	})
}

// versionLine is "atlas <version>": the tag on a release build (Makefile
// `git describe --tags`, goreleaser {{ .Tag }}), dev-<commit> otherwise.
func versionLine() string {
	return "atlas " + version
}
