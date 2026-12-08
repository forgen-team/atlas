package main

import (
	"context"
	"errors"
	"flag"
	"io"
	"os"
	"os/signal"
	"strings"
	"syscall"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/forgen-team/atlas/internal/config"
	"github.com/forgen-team/atlas/internal/mcpserver"
	"github.com/forgen-team/atlas/internal/workspace"
)

func init() {
	// Listed in the usage text only: main runs `mcp` before runCLI, because
	// runCLI migrates the databases and starts job workers, and this server
	// must only read next to a running atlas app.
	registerCLI("mcp", "usage.mcp", func(context.Context, *workspace.Manager, []string, io.Writer) error {
		return errors.New("atlas mcp is started by main, not runCLI")
	})
}

func isMCP(args []string) bool { return len(args) > 0 && args[0] == "mcp" }

// parseMCPArgs reads `atlas mcp` flags; ATLAS_MCP_WORKSPACE is the default workspace.
func parseMCPArgs(args []string) (string, error) {
	fs := flag.NewFlagSet("mcp", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	ws := fs.String("workspace", strings.TrimSpace(os.Getenv("ATLAS_MCP_WORKSPACE")), "default workspace (name or id)")
	if err := fs.Parse(args); err != nil || fs.NArg() > 0 {
		return "", errUsage
	}
	return strings.TrimSpace(*ws), nil
}

// runMCP serves the MCP tools on stdin/stdout until the client goes away.
// Nothing else may write to stdout: logs go to stderr.
func runMCP(cfg config.Config, args []string) error {
	ws, err := parseMCPArgs(args)
	if err != nil {
		return err
	}
	srv := mcpserver.New(mcpserver.Options{DataDir: cfg.DataDir, Workspace: ws, Version: version})
	defer srv.Close()
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	err = srv.Run(ctx, &mcp.StdioTransport{})
	if ctx.Err() != nil {
		return nil
	}
	return err
}
