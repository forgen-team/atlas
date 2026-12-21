package mcpserver

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/forgen-team/atlas/internal/crossrepo"
)

// other_repos answers the one question an agent cannot answer from its own
// checkout: which lines of the other repositories are tied to the lines being
// changed here. It follows the code graph from the changed lines to an HTTP
// route or request, crosses to the other side, and shows the code there —
// and the code of other repositories that use the same tables.

type outsideInput struct {
	Files []string `json:"files" jsonschema:"The changed files with their changed lines on the new side: \"path:12-40\" (or \"repo:path:12-40\", \"path#symbol\", or just \"path\" for the whole file). Repeat a path for several ranges"`
	Repo  string   `json:"repo,omitempty" jsonschema:"Absolute folder path of your checkout of the changed repository (lines are then matched to the indexed commit), or its name"`
	common
}

type outsideOutput struct {
	header
	Changed []string             `json:"changed"` // the functions and files the lines belong to
	Links   list[crossrepo.Link] `json:"links"`
}

func (s *Server) addOtherRepos() {
	mcp.AddTool(s.mcp, readOnlyTool("other_repos", "Tied code in other repositories",
		"Give the changed files with their changed lines. Returns the code lines of OTHER repositories tied to them: who calls the API behind the change (and who uses the result), which API the change calls, and who uses the same DB table — each with the code there. Use it when a change touches a request, a response, a route, a schema or a table and the other repository is not open here. No AI is used."),
		func(ctx context.Context, _ *mcp.CallToolRequest, in outsideInput) (*mcp.CallToolResult, any, error) {
			res, err := s.otherRepos(ctx, in)
			if err != nil {
				return failure(err), nil, nil
			}
			return res, nil, nil
		})
}

func (s *Server) otherRepos(ctx context.Context, in outsideInput) (*mcp.CallToolResult, error) {
	if len(in.Files) == 0 {
		return nil, errors.New("give the changed files, e.g. \"src/orders/service.ts:12-40\"")
	}
	h, err := s.reg.get(ctx, in.Workspace)
	if err != nil {
		return nil, err
	}
	found, err := crossrepo.Find(ctx, h.db, in.Files, in.Repo)
	if err != nil {
		return nil, err
	}
	held, err := heldBack(ctx, h.db)
	if err != nil {
		return nil, err
	}
	for i := range found.Links {
		l := &found.Links[i]
		if held(l.There.At) {
			l.There.Code = nil
		}
		for j := range l.Readers {
			if held(l.Readers[j].At) {
				l.Readers[j].Code = nil
			}
		}
	}
	links, notes := found.Links, found.Notes
	if len(links) == 0 {
		notes = append(notes, "No tie to another repository was found from these lines. Ties through queues, shared packages or names built at run time are not visible: search a field or route name with search_code")
	}
	if found.Partial {
		notes = append(notes, "The change reaches too much code; only part of it was walked. Give narrower lines")
	}
	return fit(clampLimit(in.Limit), func(n int) (rendered, error) {
		out := outsideOutput{header: h.header(ctx, notes...), Changed: found.Changed, Links: topN(links, n)}
		repos := map[string]int{}
		for _, l := range links {
			repo, _, _ := strings.Cut(l.There.At, ":")
			repos[repo]++
		}
		var names []string
		for r, c := range repos {
			names = append(names, fmt.Sprintf("%s %d", r, c))
		}
		slices.Sort(names)
		return rendered{summary: fmt.Sprintf("Tied places in other repositories: %d (%s), top %d shown", len(links), strings.Join(names, ", "), len(out.Links.Items)), body: out}, nil
	})
}
