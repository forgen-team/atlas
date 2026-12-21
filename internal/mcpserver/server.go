// Package mcpserver is the local MCP server of atlas (`atlas mcp`, stdio):
// it lets Claude Code ask, before a change, where the code is, what a change
// would reach, which business rules apply, and how a user journey goes.
//
// It only reads. Every workspace database is opened query_only, without
// migrations or a job runner, so it can run next to the atlas app. The one
// write is the egress record of an AI answer (the ask tool), which atlas keeps
// for every request that leaves the machine; whether AI is used at all follows
// the workspace's own settings and consent.
package mcpserver

import (
	"context"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	_ "modernc.org/sqlite" // database/sql driver "sqlite"

	"github.com/forgen-team/atlas/internal/llm"
	"github.com/forgen-team/atlas/internal/secrets"
)

// Options configure a server.
type Options struct {
	// DataDir is the atlas data folder (atlas.db and workspaces/).
	DataDir string
	// Workspace is the default workspace (id or name) when a call names none.
	Workspace string
	Version   string
	// LLMBase replaces the ATLAS_LLM_* machine knobs (tests); nil = from env.
	LLMBase *llm.Config
	// Secrets resolves stored API keys; nil = secrets.New(DataDir).
	Secrets *secrets.Store
}

// Server is the atlas MCP server.
type Server struct {
	opts Options
	reg  *registry
	mcp  *mcp.Server
}

const instructions = `atlas is a pre-read map of this company's repositories (read-only).
Before you change code:
1. Give impact a sentence about what you want to do (task) or the files you will change (files): it returns the affected files, APIs, DB tables, business areas, policy cards, people, tests and what is not visible.
2. find_code finds files, symbols, APIs, tables and business areas by name (Korean business words work too).
3. business_rules shows business rules (policy cards) and their evidence grade (code=confirmed by code, doc=matches documents, inferred=inferred).
4. ask returns an answer that cites evidence. Whether AI is used follows atlas's outbound-sending settings and consent; when it is off you get only the evidence pack.
5. journeys finds user journeys that start at a screen, by business name.
6. After you change code, other_repos takes the changed files with their changed lines and returns the code of other repositories tied to them (who calls the API, which API is called, who uses the table). search_code and read_code look into every indexed repository, also those not open here.
A result is "one summary line + JSON"; long lists return only the top N and the total. Raise limit to see more (at most 50).
With several workspaces, choose one with the workspace argument (name or id).`

// New builds the server and registers the tools.
func New(opts Options) *Server {
	s := &Server{opts: opts, reg: &registry{dataDir: opts.DataDir, def: opts.Workspace, open: map[string]*wsHandle{}}}
	version := opts.Version
	if version == "" {
		version = "dev"
	}
	s.mcp = mcp.NewServer(&mcp.Implementation{Name: "atlas", Title: "atlas", Version: version}, &mcp.ServerOptions{Instructions: instructions})
	s.addFindCode()
	s.addImpact()
	s.addOtherRepos()
	s.addCode()
	s.addBusinessRules()
	s.addAsk()
	s.addJourneys()
	return s
}

// MCP returns the underlying server (tests connect in-memory transports).
func (s *Server) MCP() *mcp.Server { return s.mcp }

// Run serves one client over t until it disconnects or ctx ends.
func (s *Server) Run(ctx context.Context, t mcp.Transport) error {
	return s.mcp.Run(ctx, t)
}

// Close closes the opened databases.
func (s *Server) Close() error { return s.reg.close() }

func readOnlyTool(name, title, description string) *mcp.Tool {
	no := false
	return &mcp.Tool{Name: name, Title: title, Description: description,
		Annotations: &mcp.ToolAnnotations{Title: title, ReadOnlyHint: true, IdempotentHint: true, DestructiveHint: &no, OpenWorldHint: &no}}
}

// common is the workspace argument every tool takes.
type common struct {
	Workspace string `json:"workspace,omitempty" jsonschema:"Workspace name or id. Empty: the default (the only one, if there is one)"`
	Limit     int    `json:"limit,omitempty" jsonschema:"Most items per list (default 10, at most 50)"`
}

// header is the part of every answer that says where it came from.
type header struct {
	Workspace string   `json:"workspace"`
	Notes     []string `json:"notes,omitempty"`
	// IndexedSources is, per code source, the commit the answer is read from.
	IndexedSources []indexedSource `json:"indexedSources,omitempty"`
}

func (h *wsHandle) header(ctx context.Context, extra ...string) header {
	notes := append(append([]string{}, h.notes...), extra...)
	idx, err := h.indexedSources(ctx)
	if err != nil {
		notes = append(notes, "Could not read which commits are indexed: "+err.Error())
	}
	return header{Workspace: h.info.Name, Notes: notes, IndexedSources: idx}
}
