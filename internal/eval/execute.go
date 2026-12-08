package eval

import (
	"context"
	"database/sql"
	"errors"
	"fmt"

	"github.com/forgen-team/atlas/internal/ask"
	"github.com/forgen-team/atlas/internal/egress"
	"github.com/forgen-team/atlas/internal/i18n"
	"github.com/forgen-team/atlas/internal/impact"
)

// outcome is what running one item produced.
type outcome struct {
	TurnID, Turn2ID, ImpactRunID string
	Facts                        Facts
	Error                        string
}

// Execute asks every not-yet-run item of a stored run (repeat 2 = twice),
// runs the impact analysis of change-impact items, and stores each result
// with its facts. One item's failure is stored on that item; only a
// database failure or cancellation fails the run. client nil (or the run's
// noLlm) answers with evidence packs only.
func Execute(ctx context.Context, db *sql.DB, client *egress.Client, runID string) (Run, error) {
	list, err := queryRuns(ctx, db, `r.id = ?`, 1, runID)
	if err != nil {
		return Run{}, err
	}
	if len(list) == 0 {
		return Run{}, fmt.Errorf("run %s: %w", runID, ErrNotFound)
	}
	r := list[0]
	if r.Config.NoLLM {
		client = nil
	}
	if err := setState(ctx, db, runID, StateRunning, ""); err != nil {
		return r, err
	}
	if err := executeItems(ctx, db, client, r); err != nil {
		return r, errors.Join(err, setState(context.WithoutCancel(ctx), db, runID, StateFailed, err.Error()))
	}
	if err := setState(ctx, db, runID, StateDone, ""); err != nil {
		return r, err
	}
	return Get(ctx, db, r.WorkspaceID, runID)
}

func executeItems(ctx context.Context, db *sql.DB, client *egress.Client, r Run) error {
	results, err := loadResults(ctx, db, r.ID)
	if err != nil {
		return err
	}
	engine := ask.Engine{DB: db, WorkspaceID: r.WorkspaceID, LLM: client}
	for _, res := range results {
		if res.TurnID != "" || res.Error != "" {
			continue // already run (the job was resumed)
		}
		out, err := runItem(ctx, db, &engine, client, r, res.Item)
		if err != nil {
			return err
		}
		if err := storeOutcome(ctx, db, r.ID, res.Item.ID, out); err != nil {
			return err
		}
	}
	return nil
}

func runItem(ctx context.Context, db *sql.DB, engine *ask.Engine, client *egress.Client, r Run, it Item) (outcome, error) {
	var out outcome
	t, askErr := engine.Ask(ctx, ask.Input{Question: it.Question, NoLLM: r.Config.NoLLM}, func(ask.Event) {})
	if ctx.Err() != nil {
		return out, ctx.Err()
	}
	if t.ID == "" {
		out.Error = errText(askErr, i18n.T("srv.eval.exec.ask_failed"))
		return out, nil
	}
	out.TurnID, out.Error = t.ID, errText(askErr, "")
	f, err := turnFacts(ctx, db, t)
	if err != nil {
		return out, err
	}
	if r.Config.Repeat == 2 {
		t2, err2 := engine.Ask(ctx, ask.Input{Question: it.Question, NoLLM: r.Config.NoLLM}, func(ask.Event) {})
		if ctx.Err() != nil {
			return out, ctx.Err()
		}
		if t2.ID != "" {
			f2, err := turnFacts(ctx, db, t2)
			if err != nil {
				return out, err
			}
			out.Turn2ID, f.Set2, f.Repeated = t2.ID, f2.Set, true
		}
		if err2 != nil && out.Error == "" {
			out.Error = i18n.T("srv.eval.exec.repeat", err2.Error())
		}
	}
	if err := impactFacts(ctx, db, client, r, it, &f, &out); err != nil {
		return out, err
	}
	out.Facts = f
	return out, nil
}

// impactFacts runs the impact analysis of a change-impact item and checks
// which of the user's broken places it found.
func impactFacts(ctx context.Context, db *sql.DB, client *egress.Client, r Run, it Item, f *Facts, out *outcome) error {
	if it.Type != TypeImpact {
		return nil
	}
	if len(it.Change) == 0 {
		f.ImpactError = i18n.T("srv.eval.exec.no_change")
		return nil
	}
	in := impact.Input{Kind: impact.KindSymbols, Targets: it.Change, NoLLM: r.Config.NoLLM || client == nil}
	run, err := impact.Create(ctx, db, r.WorkspaceID, in)
	if errors.Is(err, impact.ErrBadInput) {
		f.ImpactError = err.Error()
		return nil
	}
	if err != nil {
		return err
	}
	out.ImpactRunID = run.ID
	run, err = impact.Execute(ctx, db, client, run.ID)
	if err != nil {
		return err
	}
	if run.State == impact.StateFailed {
		// atlas could not find them: they count as missed in the recall
		f.ImpactError, f.Breaks = run.Error, breakFacts(it.Breaks, nil)
		return nil
	}
	f.Breaks = breakFacts(it.Breaks, run.Graph)
	if run.Graph != nil {
		f.ImpactNodes = len(run.Graph.Nodes)
	}
	return nil
}

func errText(err error, fallback string) string {
	if err != nil {
		return err.Error()
	}
	return fallback
}

func storeOutcome(ctx context.Context, db *sql.DB, runID, itemID string, out outcome) error {
	if out.TurnID == "" && out.Error == "" {
		out.Error = i18n.T("srv.eval.exec.no_result")
	}
	_, err := db.ExecContext(ctx, `UPDATE eval_results SET turn_id = ?, turn2_id = ?, impact_run_id = ?, facts_json = ?, error = ?
		WHERE run_id = ? AND item_id = ?`, out.TurnID, nullable(out.Turn2ID), nullable(out.ImpactRunID), mustJSON(out.Facts),
		nullable(out.Error), runID, itemID)
	if err != nil {
		return fmt.Errorf("eval: store result: %w", err)
	}
	return nil
}
