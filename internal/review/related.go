package review

import (
	"context"
	"database/sql"
	"errors"

	"github.com/forgen-team/atlas/internal/cards"
	"github.com/forgen-team/atlas/internal/evidence"
)

// RelatedLink is a link of a card seen from that card: the other end, and
// its title when the other end is a card or a component ("<저장소>/<이름>")
// (the 관련 section of the card detail; no title = only the id is known).
type RelatedLink struct {
	ID         int64  `json:"id"`
	Rel        string `json:"rel"`
	Method     string `json:"method"`
	Outgoing   bool   `json:"outgoing"`
	OtherKind  string `json:"otherKind"`
	OtherID    string `json:"otherId"`
	OtherTitle string `json:"otherTitle,omitempty"`
}

// Related lists the links of a card (links rows with kind "card").
func Related(ctx context.Context, db evidence.DB, cardID string) ([]RelatedLink, error) {
	links, err := cards.Links(ctx, db, "card", cardID)
	if err != nil {
		return nil, err
	}
	out := make([]RelatedLink, 0, len(links))
	for _, l := range links {
		r := RelatedLink{ID: l.ID, Rel: l.Rel, Method: l.Method, Outgoing: l.FromKind == "card" && l.FromID == cardID,
			OtherKind: l.ToKind, OtherID: l.ToID}
		if !r.Outgoing {
			r.OtherKind, r.OtherID = l.FromKind, l.FromID
		}
		if q := titleQuery[r.OtherKind]; q != "" {
			err := db.QueryRowContext(ctx, q, r.OtherID).Scan(&r.OtherTitle)
			if err != nil && !errors.Is(err, sql.ErrNoRows) {
				return nil, err
			}
		}
		out = append(out, r)
	}
	return out, nil
}

// titleQuery reads the title of a link's other end by its kind.
var titleQuery = map[string]string{
	"card": `SELECT title FROM cards WHERE id = ?`,
	"component": `SELECT COALESCE(s.name || '/', '') || c.name FROM components c
		LEFT JOIN sources s ON s.id = c.source_id WHERE c.id = ?`,
}
