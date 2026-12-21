package egress

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/csv"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"strconv"
	"strings"
	"time"

	"github.com/forgen-team/atlas/internal/evidence"
	"github.com/forgen-team/atlas/internal/id"
	"github.com/forgen-team/atlas/internal/llm"
)

// Redactions is egress_log.redactions_json: counts by kind, never values.
type Redactions struct {
	Counts  map[string]int `json:"counts"`
	Total   int            `json:"total"`
	Markers int            `json:"markers"`
}

// record writes llm_calls, egress_log (hash and size, not the payload) and
// llm_outputs (the raw output) in one transaction.
func record(ctx context.Context, db *sql.DB, call llm.Call, text string, st *sendState, dest string, evidenceIDs []string) error {
	if evidenceIDs == nil {
		evidenceIDs = []string{}
	}
	ids, err := json.Marshal(evidenceIDs)
	if err != nil {
		return err
	}
	red, err := json.Marshal(Redactions{Counts: st.report.Counts, Total: st.report.Total, Markers: st.report.Markers})
	if err != nil {
		return err
	}
	at := id.Time(call.At)
	raw := call.Raw
	if raw == "" {
		raw = text
	}
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }() // no-op after Commit
	if _, err := tx.ExecContext(ctx, `INSERT INTO llm_calls (id, point, provider, model, input_tokens, output_tokens, cache_read_tokens, cost_usd, ok, error, at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`, call.ID, string(call.Point), call.Provider, call.Model,
		call.InputTokens, call.OutputTokens, call.CacheReadTokens, call.CostUSD, boolInt(call.OK), nullable(call.Error), at); err != nil {
		return fmt.Errorf("egress: insert llm_calls: %w", err)
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO egress_log (llm_call_id, destination, evidence_ids_json, bytes, redactions_json, payload_sha256, at)
		VALUES (?, ?, ?, ?, ?, ?, ?)`, call.ID, dest, string(ids), len(st.payload), string(red), SHA256(st.payload), at); err != nil {
		return fmt.Errorf("egress: insert egress_log: %w", err)
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO llm_outputs (llm_call_id, raw, verify_log_json) VALUES (?, ?, '[]')`, call.ID, raw); err != nil {
		return fmt.Errorf("egress: insert llm_outputs: %w", err)
	}
	return tx.Commit()
}

// SetVerifyLog stores the citation check result of a call's output (DESIGN §6.4 step 6).
func SetVerifyLog(ctx context.Context, db evidence.DB, callID string, log any) error {
	b, err := json.Marshal(log)
	if err != nil {
		return err
	}
	_, err = db.ExecContext(ctx, `UPDATE llm_outputs SET verify_log_json = ? WHERE llm_call_id = ?`, string(b), callID)
	return err
}

// SHA256 is the hex digest egress_log keeps instead of the payload.
func SHA256(s string) string {
	sum := sha256.Sum256([]byte(s))
	return hex.EncodeToString(sum[:])
}

func boolInt(b bool) int {
	if b {
		return 1
	}
	return 0
}

func nullable(s string) any {
	if s == "" {
		return nil
	}
	return s
}

// dayStart is local midnight of t, as the stored UTC timestamp text.
func dayStart(t time.Time) string {
	y, m, d := t.Date()
	return id.Time(time.Date(y, m, d, 0, 0, 0, 0, t.Location()))
}

// Today counts the calls since local midnight and the cost that is billed per
// call: the gateway runs a logged-in Claude subscription (its cost_usd is a
// price-table estimate, nothing is charged), so its calls count against the
// daily call cap only, not the dollar cap (owner 2026-12-14).
func Today(ctx context.Context, db evidence.DB, now time.Time) (calls int, costUSD float64, err error) {
	err = db.QueryRowContext(ctx, `SELECT COUNT(*), COALESCE(SUM(CASE WHEN provider = ? THEN 0 ELSE cost_usd END), 0) FROM llm_calls WHERE at >= ?`,
		llm.ProviderGateway, dayStart(now)).Scan(&calls, &costUSD)
	if err != nil {
		return 0, 0, fmt.Errorf("egress: today's usage: %w", err)
	}
	return calls, costUSD, nil
}

// LogRow is one egress_log row with its llm_calls figures.
type LogRow struct {
	ID           int64      `json:"id"`
	At           string     `json:"at"`
	CallID       string     `json:"callId"`
	Point        string     `json:"point"`
	Provider     string     `json:"provider"`
	Model        string     `json:"model"`
	Destination  string     `json:"destination"`
	EvidenceIDs  []string   `json:"evidenceIds"`
	Bytes        int        `json:"bytes"`
	Redactions   Redactions `json:"redactions"`
	SHA256       string     `json:"payloadSha256"`
	OK           bool       `json:"ok"`
	Error        string     `json:"error,omitempty"`
	InputTokens  int        `json:"inputTokens"`
	OutputTokens int        `json:"outputTokens"`
	CostUSD      float64    `json:"costUsd"`
}

// List returns the log between local days from and to (inclusive, either
// may be zero for open), newest first, at most limit rows (0 = 1000).
func List(ctx context.Context, db evidence.DB, from, to time.Time, limit int) ([]LogRow, error) {
	if limit <= 0 {
		limit = 1000
	}
	lo, hi := "", "9999"
	if !from.IsZero() {
		lo = dayStart(from)
	}
	if !to.IsZero() {
		hi = dayStart(to.AddDate(0, 0, 1))
	}
	rows, err := db.QueryContext(ctx, `SELECT e.id, e.at, e.llm_call_id, c.point, c.provider, c.model, e.destination, e.evidence_ids_json,
		e.bytes, e.redactions_json, e.payload_sha256, c.ok, COALESCE(c.error, ''), COALESCE(c.input_tokens, 0),
		COALESCE(c.output_tokens, 0), COALESCE(c.cost_usd, 0)
		FROM egress_log e JOIN llm_calls c ON c.id = e.llm_call_id WHERE e.at >= ? AND e.at < ? ORDER BY e.at DESC, e.id DESC LIMIT ?`, lo, hi, limit)
	if err != nil {
		return nil, fmt.Errorf("egress: list: %w", err)
	}
	defer rows.Close()
	out := []LogRow{}
	for rows.Next() {
		r, err := scanLog(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

func scanLog(rows *sql.Rows) (LogRow, error) {
	var r LogRow
	var ids, red string
	var ok int
	if err := rows.Scan(&r.ID, &r.At, &r.CallID, &r.Point, &r.Provider, &r.Model, &r.Destination, &ids, &r.Bytes, &red, &r.SHA256,
		&ok, &r.Error, &r.InputTokens, &r.OutputTokens, &r.CostUSD); err != nil {
		return r, err
	}
	r.OK = ok == 1
	if err := json.Unmarshal([]byte(ids), &r.EvidenceIDs); err != nil {
		return r, fmt.Errorf("egress_log %d evidence ids: %w", r.ID, err)
	}
	if err := json.Unmarshal([]byte(red), &r.Redactions); err != nil {
		return r, fmt.Errorf("egress_log %d redactions: %w", r.ID, err)
	}
	return r, nil
}

// WriteCSV writes rows as CSV (UTF-8 with BOM so spreadsheet apps read Korean).
func WriteCSV(w io.Writer, rows []LogRow) error {
	if _, err := io.WriteString(w, "\uFEFF"); err != nil {
		return err
	}
	cw := csv.NewWriter(w)
	if err := cw.Write([]string{"at", "point", "provider", "model", "destination", "evidence_count", "evidence_ids", "bytes",
		"redactions", "payload_sha256", "ok", "input_tokens", "output_tokens", "cost_usd", "error"}); err != nil {
		return err
	}
	for _, r := range rows {
		rec := []string{r.At, r.Point, r.Provider, r.Model, r.Destination, strconv.Itoa(len(r.EvidenceIDs)), strings.Join(r.EvidenceIDs, " "),
			strconv.Itoa(r.Bytes), strconv.Itoa(r.Redactions.Total), r.SHA256, strconv.FormatBool(r.OK), strconv.Itoa(r.InputTokens),
			strconv.Itoa(r.OutputTokens), strconv.FormatFloat(r.CostUSD, 'f', 6, 64), r.Error}
		if err := cw.Write(rec); err != nil {
			return err
		}
	}
	cw.Flush()
	return cw.Error()
}
