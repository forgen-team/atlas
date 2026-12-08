package cards

import (
	"context"
	"database/sql"
)

// StatusHook runs inside the transaction that changed a card's status (from →
// to, both non-empty and different). An error rolls the change back.
type StatusHook func(ctx context.Context, tx *sql.Tx, cardID, from, to string) error

var statusHooks []StatusHook

// OnStatusChange registers h for every later card status change. Register
// at program start (package init), not while cards are being changed.
func OnStatusChange(h StatusHook) { statusHooks = append(statusHooks, h) }

func runStatusHooks(ctx context.Context, tx *sql.Tx, cardID, from, to string) error {
	if from == to {
		return nil
	}
	for _, h := range statusHooks {
		if err := h(ctx, tx, cardID, from, to); err != nil {
			return err
		}
	}
	return nil
}
