//go:build punisher

package export

import (
	"context"
	"encoding/csv"
	"encoding/json"
	"fmt"
	"io"

	"github.com/forgen-team/atlas/internal/evidence"
)

// Copy-export formats (when there is no punisher to send to).
const (
	FormatJSON = "json"
	FormatCSV  = "csv"
)

// WriteCopy writes every eligible card as JSON ({"cards":[Out…]}) or CSV
// (external_id, front, back, source_url, kind, title — a header row first).
func WriteCopy(ctx context.Context, db evidence.DB, format string, w io.Writer) error {
	if format != FormatJSON && format != FormatCSV {
		return fmt.Errorf("format 은 json 또는 csv 입니다 (%q)", format)
	}
	o, err := LoadOptions(ctx, db)
	if err != nil {
		return err
	}
	outs, err := Eligible(ctx, db, o)
	if err != nil {
		return err
	}
	if outs == nil {
		outs = []Out{}
	}
	if format == FormatJSON {
		enc := json.NewEncoder(w)
		enc.SetIndent("", "  ")
		return enc.Encode(map[string]any{"cards": outs})
	}
	cw := csv.NewWriter(w)
	if err := cw.Write([]string{"external_id", "front", "back", "source_url", "kind", "title"}); err != nil {
		return err
	}
	for _, c := range outs {
		if err := cw.Write([]string{c.ExternalID, c.Front, c.Back, c.SourceURL, c.Kind, c.Title}); err != nil {
			return err
		}
	}
	cw.Flush()
	return cw.Error()
}
