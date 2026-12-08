package cards

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/forgen-team/atlas/internal/evidence"
	"github.com/forgen-team/atlas/internal/extract"
	"github.com/forgen-team/atlas/internal/id"
	"github.com/forgen-team/atlas/internal/jobs"
)

// ReanchorJobKind is the jobs.kind of re-anchoring.
const ReanchorJobKind = "reanchor"

// Re-anchoring needs the new snapshot's symbols, so it is queued once the
// snapshot's extraction is done (snapshot → extract → reanchor).
func init() { extract.OnDone(QueueReanchors) }

// QueueReanchors queues a reanchor job for every source's newest extracted
// snapshot that has code evidence pinned elsewhere (input hash = snapshot
// id, so each snapshot is re-anchored once). It writes the jobs rows
// directly (hooks get no runner); the runner picks them up on its next poll.
func QueueReanchors(ctx context.Context, db *sql.DB, workspaceID string) error {
	rows, err := db.QueryContext(ctx, `SELECT s.id FROM snapshots s
		WHERE s.status = 'done' AND s.id = (SELECT t.id FROM snapshots t WHERE t.source_id = s.source_id AND t.status = 'done' ORDER BY t.taken_at DESC, t.id DESC LIMIT 1)
		  AND EXISTS (SELECT 1 FROM extract_runs r WHERE r.snapshot_id = s.id)
		  AND EXISTS (SELECT 1 FROM evidence e WHERE e.kind = ? AND e.source_id = s.source_id AND e.state != ? AND e.content_version != s.commit_sha)
		  AND NOT EXISTS (SELECT 1 FROM jobs j WHERE j.kind = ? AND j.input_hash = s.id)`,
		evidence.KindCodeSpan, evidence.StateOrphaned, ReanchorJobKind)
	if err != nil {
		return fmt.Errorf("find snapshots to re-anchor: %w", err)
	}
	var snaps []string
	for rows.Next() {
		var sid string
		if err := rows.Scan(&sid); err != nil {
			rows.Close()
			return err
		}
		snaps = append(snaps, sid)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}
	for _, sid := range snaps {
		input, err := json.Marshal(ReanchorInput{SnapshotID: sid})
		if err != nil {
			return err
		}
		if _, err := db.ExecContext(ctx, `INSERT INTO jobs (id, kind, workspace_id, input_hash, state, created_at, input_json) VALUES (?, ?, ?, ?, ?, ?, ?)`,
			id.New(), ReanchorJobKind, nullable(workspaceID), sid, jobs.Queued, id.Now(), string(input)); err != nil {
			return fmt.Errorf("queue reanchor: %w", err)
		}
	}
	return nil
}

// Recheck event reasons (recheck_events.reason).
const (
	ReasonSpanChanged      = "span_changed"      // code span differs → confirmed claims need a recheck
	ReasonReextract        = "reextract"         // unreviewed claim's evidence changed → extract it again
	ReasonDocChanged       = "doc_changed"       // quote no longer in the new document version
	ReasonOrphaned         = "orphaned"          // every evidence of the claim is gone
	ReasonEvidenceOrphaned = "evidence_orphaned" // one of several evidence rows is gone
	ReasonGradeDropped     = "grade_dropped"     // moved evidence no longer backs the claim's literals
	ReasonRecheckedAuto    = "rechecked_auto"    // a checked claim's span moved with new text that still backs it (resolved at once)
)

// MinSimilarity is the token similarity a window needs to count as the same
// span when its symbol is gone (design §4.5) [hypothesis, to be tuned].
const MinSimilarity = 0.8

// ReanchorInput: snapshotId re-anchors code evidence of that snapshot's
// source; sourceId (a non-git source) re-anchors its document evidence.
type ReanchorInput struct {
	SnapshotID string `json:"snapshotId,omitempty"`
	SourceID   string `json:"sourceId,omitempty"`
}

// ReanchorResult counts evidence outcomes and claim changes.
type ReanchorResult struct {
	Checked      int `json:"checked"`
	Live         int `json:"live"`
	Moved        int `json:"moved"`
	Changed      int `json:"changed"`
	Orphaned     int `json:"orphaned"`
	NeedsRecheck int `json:"needsRecheck"` // claims moved to needs_recheck
	Reextract    int `json:"reextract"`    // unreviewed claims marked for re-extraction
	ClaimsGone   int `json:"claimsOrphaned"`
	// AutoRechecked: checked claims whose evidence text changed but still backs them (rechecked_auto events).
	AutoRechecked int `json:"autoRechecked"`
}

// ReanchorJob is the jobs handler of ReanchorJobKind.
func ReanchorJob(ctx context.Context, db *sql.DB, job jobs.Job) (any, error) {
	var in ReanchorInput
	if err := json.Unmarshal(job.Input, &in); err != nil {
		return nil, fmt.Errorf("reanchor job input: %w", err)
	}
	switch {
	case in.SnapshotID != "":
		return ReanchorCode(ctx, db, in.SnapshotID)
	case in.SourceID != "":
		return ReanchorItems(ctx, db, in.SourceID)
	}
	return nil, errors.New("reanchor job needs snapshotId or sourceId")
}

// outcome of locating one evidence in the new state.
type outcome struct {
	kind string // evidence.StateLive / StateMoved / StateChanged / StateOrphaned
	next evidence.Evidence
}

// ReanchorCode moves the code evidence of the snapshot's source onto it
// (design §4.5 step 1), in one transaction. Evidence already pinned to this
// commit, orphaned, or pinned to a newer snapshot is left alone.
func ReanchorCode(ctx context.Context, db *sql.DB, snapshotID string) (ReanchorResult, error) {
	var res ReanchorResult
	err := inTx(ctx, db, func(tx *sql.Tx) error {
		snap, err := evidence.GetSnapshot(ctx, tx, snapshotID)
		if err != nil {
			return err
		}
		evs, err := evidence.Query(ctx, tx, `kind = ? AND source_id = ? AND state != ? AND content_version != ?
			AND NOT EXISTS (SELECT 1 FROM snapshots o WHERE o.id = json_extract(evidence.locator_json, '$.snapshotId') AND o.taken_at > ?)`,
			evidence.KindCodeSpan, snap.SourceID, evidence.StateOrphaned, snap.Commit, snap.TakenAt)
		if err != nil {
			return err
		}
		files := fileCache{tx: tx, snapshotID: snapshotID, files: map[string]*file{}}
		var outs []outcome
		for _, ev := range evs {
			out, err := locateCode(ctx, tx, snap, ev, &files)
			if err != nil {
				return err
			}
			outs = append(outs, out)
		}
		return applyAll(ctx, tx, evs, outs, &res)
	})
	return res, err
}

// ReanchorItems re-checks document / ticket / PR evidence of a source
// against the current raw_items (design §4.5 step 2): a new version whose
// text still contains the quote keeps the evidence; otherwise it changed.
func ReanchorItems(ctx context.Context, db *sql.DB, sourceID string) (ReanchorResult, error) {
	var res ReanchorResult
	err := inTx(ctx, db, func(tx *sql.Tx) error {
		evs, err := evidence.Query(ctx, tx, `source_id = ? AND kind != ? AND state != ? AND json_extract(locator_json, '$.itemId') IS NOT NULL`,
			sourceID, evidence.KindCodeSpan, evidence.StateOrphaned)
		if err != nil {
			return err
		}
		var keep []evidence.Evidence
		var outs []outcome
		for _, ev := range evs {
			out, changed, err := locateItem(ctx, tx, ev)
			if err != nil {
				return err
			}
			if changed {
				keep, outs = append(keep, ev), append(outs, out)
			}
		}
		return applyAll(ctx, tx, keep, outs, &res)
	})
	return res, err
}

func locateItem(ctx context.Context, tx *sql.Tx, ev evidence.Evidence) (outcome, bool, error) {
	next := ev
	it, err := evidence.GetItem(ctx, tx, ev.Locator.ItemID)
	if errors.Is(err, evidence.ErrNotFound) {
		next.State = evidence.StateOrphaned
		return outcome{kind: evidence.StateOrphaned, next: next}, true, nil
	}
	if err != nil {
		return outcome{}, false, err
	}
	if it.Version == ev.Anchor.ContentVersion {
		return outcome{}, false, nil
	}
	next.Anchor.ContentVersion, next.Locator.DocVersion, next.Locator.URL = it.Version, it.Version, it.URL
	next.State = evidence.StateLive
	if !evidence.QuoteIn(it.Title+"\n"+it.Body, ev.Quote) {
		next.State = evidence.StateChanged
	}
	return outcome{kind: next.State, next: next}, true, nil
}

// applyAll writes each new anchor, updates the claims that use it, then
// refreshes the touched cards.
func applyAll(ctx context.Context, tx *sql.Tx, evs []evidence.Evidence, outs []outcome, res *ReanchorResult) error {
	touched := map[string]bool{}
	for i, ev := range evs {
		res.Checked++
		if err := evidence.UpdateAnchor(ctx, tx, outs[i].next); err != nil {
			return err
		}
		count(res, outs[i].kind)
		cardIDs, err := applyClaims(ctx, tx, ev, outs[i], res)
		if err != nil {
			return err
		}
		for _, c := range cardIDs {
			touched[c] = true
		}
	}
	for cardID := range touched {
		if err := refreshCard(ctx, tx, cardID); err != nil {
			return err
		}
	}
	return nil
}

func count(res *ReanchorResult, kind string) {
	switch kind {
	case evidence.StateLive:
		res.Live++
	case evidence.StateMoved:
		res.Moved++
	case evidence.StateChanged:
		res.Changed++
	case evidence.StateOrphaned:
		res.Orphaned++
	}
}

type usingClaim struct{ id, cardID, status, grade string }

func claimsUsing(ctx context.Context, tx *sql.Tx, evidenceID string) ([]usingClaim, error) {
	rows, err := tx.QueryContext(ctx, `SELECT c.id, c.card_id, c.status, c.grade FROM claims c JOIN claim_evidence ce ON ce.claim_id = c.id
		WHERE ce.evidence_id = ? ORDER BY c.id`, evidenceID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []usingClaim
	for rows.Next() {
		var c usingClaim
		if err := rows.Scan(&c.id, &c.cardID, &c.status, &c.grade); err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

// applyClaims updates the claims using ev for its outcome and returns their card ids.
func applyClaims(ctx context.Context, tx *sql.Tx, ev evidence.Evidence, out outcome, res *ReanchorResult) ([]string, error) {
	if (out.kind == evidence.StateLive || out.kind == evidence.StateMoved) && out.next.Quote == ev.Quote {
		return nil, nil // same text: claims are unaffected
	}
	claims, err := claimsUsing(ctx, tx, ev.ID)
	if err != nil {
		return nil, err
	}
	var cardIDs []string
	for _, c := range claims {
		cardIDs = append(cardIDs, c.cardID)
		var err error
		switch out.kind {
		case evidence.StateChanged:
			err = onChanged(ctx, tx, c, ev, out.next, res)
		case evidence.StateOrphaned:
			err = onOrphaned(ctx, tx, c, ev, res)
		default:
			err = onMoved(ctx, tx, c, ev, out.next, res)
		}
		if err != nil {
			return nil, err
		}
	}
	return cardIDs, nil
}

func onChanged(ctx context.Context, tx *sql.Tx, c usingClaim, before, after evidence.Evidence, res *ReanchorResult) error {
	reason := ReasonSpanChanged
	if before.Kind != evidence.KindCodeSpan {
		reason = ReasonDocChanged
	}
	switch c.status {
	case Confirmed, AutoConfirmed: // 결정 14: a machine-checked claim comes back as 근거 바뀜 too
		if err := setStatus(ctx, tx, c.id, c.status, NeedsRecheck); err != nil {
			return err
		}
		res.NeedsRecheck++
	case NeedsRecheck:
	case Unreviewed:
		reason = ReasonReextract
		res.Reextract++
	default:
		return nil
	}
	return addEvent(ctx, tx, c, before, after, reason)
}

func onOrphaned(ctx context.Context, tx *sql.Tx, c usingClaim, ev evidence.Evidence, res *ReanchorResult) error {
	var live int
	if err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM claim_evidence ce JOIN evidence e ON e.id = ce.evidence_id
		WHERE ce.claim_id = ? AND e.state != ?`, c.id, evidence.StateOrphaned).Scan(&live); err != nil {
		return err
	}
	if live == 0 {
		if c.status == Orphaned {
			return nil
		}
		if err := setStatus(ctx, tx, c.id, c.status, Orphaned); err != nil {
			return err
		}
		res.ClaimsGone++
		return addEvent(ctx, tx, c, ev, evidence.Evidence{}, ReasonOrphaned)
	}
	if !checkedClaim(c.status) {
		return nil
	}
	if err := setStatus(ctx, tx, c.id, c.status, NeedsRecheck); err != nil {
		return err
	}
	res.NeedsRecheck++
	return addEvent(ctx, tx, c, ev, evidence.Evidence{}, ReasonEvidenceOrphaned)
}

// onMoved: the span moved with different text that is not a value change (a
// rename). A confirmed claim whose grade drops because of it needs a recheck.
func onMoved(ctx context.Context, tx *sql.Tx, c usingClaim, before, after evidence.Evidence, res *ReanchorResult) error {
	grade, _, err := regradeClaim(ctx, tx, c.id)
	if err != nil {
		return err
	}
	if !checkedClaim(c.status) {
		return nil
	}
	if evidence.GradeRank(grade) >= evidence.GradeRank(c.grade) {
		// The machine re-checked it: the text moved and still backs the claim, so
		// it stays checked. The event is resolved at once (규칙 바뀜 요약's 자동 재확인됨).
		res.AutoRechecked++
		return addEvent(ctx, tx, c, before, after, ReasonRecheckedAuto)
	}
	if err := setStatus(ctx, tx, c.id, c.status, NeedsRecheck); err != nil {
		return err
	}
	res.NeedsRecheck++
	return addEvent(ctx, tx, c, before, after, ReasonGradeDropped)
}

// checkedClaim: confirmed by a person or by the machine — re-anchoring sends it to needs_recheck when its evidence changes.
func checkedClaim(status string) bool { return status == Confirmed || status == AutoConfirmed }

// addEvent records a recheck event with the claim's status before it
// (from_status). A ReasonRecheckedAuto event needs no person: it is resolved when made.
func addEvent(ctx context.Context, tx *sql.Tx, c usingClaim, before, after evidence.Evidence, reason string) error {
	diff := ""
	if after.ID != "" && after.Quote != before.Quote {
		diff = LineDiff(before.Quote, after.Quote)
	}
	now := id.Now()
	var resolved any
	if reason == ReasonRecheckedAuto {
		resolved = now
	}
	_, err := tx.ExecContext(ctx, `INSERT INTO recheck_events (claim_id, evidence_id, reason, before_ref, after_ref, diff, created_at, resolved_at, from_status)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)`, c.id, before.ID, reason, nullable(ref(before)), nullable(ref(after)), nullable(diff), now, resolved, c.status)
	if err != nil {
		return fmt.Errorf("insert recheck event: %w", err)
	}
	return nil
}

// ref names an evidence position: "repo:path:12-14@commit" or "item:<id>@<version>".
func ref(ev evidence.Evidence) string {
	switch {
	case ev.ID == "":
		return ""
	case ev.Kind == evidence.KindCodeSpan:
		l := ev.Locator
		return fmt.Sprintf("%s:%s:%d-%d@%s", l.Repo, l.Path, l.StartLine, l.EndLine, ev.Anchor.ContentVersion)
	}
	return fmt.Sprintf("item:%s@%s", ev.Locator.ItemID, ev.Anchor.ContentVersion)
}
