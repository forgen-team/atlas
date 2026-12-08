package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"io"
	"strconv"
	"strings"

	"github.com/forgen-team/atlas/internal/egress"
	"github.com/forgen-team/atlas/internal/i18n"
	"github.com/forgen-team/atlas/internal/impact"
	"github.com/forgen-team/atlas/internal/jobs"
	"github.com/forgen-team/atlas/internal/secrets"
	"github.com/forgen-team/atlas/internal/workspace"
)

func init() {
	registerCLI("impact", "usage.impact", func(ctx context.Context, m *workspace.Manager, args []string, out io.Writer) error {
		if len(args) < 2 {
			return errUsage
		}
		return impactCLI(ctx, m, args[0], args[1:], out)
	})
	// The L7 summary needs the data folder's secret store (API key / gateway token).
	registerJob(impact.JobKind, func(dataDir string) jobs.Handler {
		return impact.JobHandler(func(db *sql.DB) *egress.Client { return egress.New(db, secrets.New(dataDir)) })
	})
}

// parseImpactArgs reads the input flags (values can be several words, so no flag package).
func parseImpactArgs(args []string) (in impact.Input, asJSON bool, err error) {
	for i := 0; i < len(args); i++ {
		next := func() (string, error) {
			if i+1 >= len(args) {
				return "", errUsage
			}
			i++
			return args[i], nil
		}
		var v string
		switch args[i] {
		case "--symbol":
			v, err = next()
			in.Kind, in.Targets = impact.KindSymbols, append(in.Targets, v)
		case "--diff":
			err = parseDiffArg(args, &i, &in)
		case "--pr":
			err = parsePRArg(args, &i, &in)
		case "--depth":
			if v, err = next(); err == nil {
				in.Depth, err = strconv.Atoi(v)
			}
		case "--predict":
			v, err = next()
			in.Prediction = v
		case "--no-llm":
			in.NoLLM = true
		case "--json":
			asJSON = true
		default:
			return in, false, errUsage
		}
		if err != nil {
			return in, false, errUsage
		}
	}
	return in, asJSON, nil
}

func parseDiffArg(args []string, i *int, in *impact.Input) error {
	if *i+2 >= len(args) {
		return errUsage
	}
	base, head, ok := strings.Cut(args[*i+2], "..")
	if !ok {
		return errUsage
	}
	in.Kind, in.Source, in.Base, in.Head = impact.KindDiff, args[*i+1], base, strings.TrimPrefix(head, ".")
	*i += 2
	return nil
}

func parsePRArg(args []string, i *int, in *impact.Input) error {
	rest := args[*i+1:]
	in.Kind = impact.KindPR
	for j := 0; j < len(rest) && j < 2 && !strings.HasPrefix(rest[j], "--"); j++ {
		if n, err := strconv.Atoi(rest[j]); err == nil {
			in.PR = n
			*i += j + 1
			return nil
		}
		in.Source = rest[j]
	}
	return errUsage
}

func impactCLI(ctx context.Context, m *workspace.Manager, wsRef string, args []string, out io.Writer) error {
	in, asJSON, err := parseImpactArgs(args)
	if err != nil {
		return err
	}
	ws, err := m.Open(ctx, wsRef)
	if err != nil {
		return err
	}
	run, err := impact.Start(ctx, ws.DB(), ws.Jobs, ws.ID, in)
	if err != nil {
		return err
	}
	if run, err = waitImpact(ctx, ws.DB(), run); err != nil {
		return err
	}
	if asJSON {
		enc := json.NewEncoder(out)
		enc.SetIndent("", "  ")
		return enc.Encode(run)
	}
	if run.State == impact.StateFailed {
		return i18n.Errorf("impact.failed", run.Error)
	}
	_, err = io.WriteString(out, impact.Markdown(run))
	return err
}
