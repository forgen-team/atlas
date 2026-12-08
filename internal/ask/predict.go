package ask

import (
	"context"
	"encoding/json"
	"strings"

	"github.com/forgen-team/atlas/internal/evidence"
	"github.com/forgen-team/atlas/internal/id"
)

// PredictionDiff compares the user's guess with the verified answer (design
// §2 step 4, §3 S5 "일치 n / 빠뜨림 n / 틀림 n"), deterministically:
//   - matched / missed: answer claims that share a concept with the guess, or not;
//   - wrong: values and names of the guess found in no claim and no cited (or,
//     without a model, no pack) evidence;
//   - found: values and names of the guess that the evidence does hold.
type PredictionDiff struct {
	Matched []int    `json:"matched"`
	Missed  []int    `json:"missed"`
	Wrong   []string `json:"wrong"`
	Found   []string `json:"found"`
}

// ComparePrediction builds the diff of prediction against the answer and pack.
func ComparePrediction(prediction string, a Answer, pack Pack) PredictionDiff {
	d := PredictionDiff{Matched: []int{}, Missed: []int{}, Wrong: []string{}, Found: []string{}}
	guess := termSet(prediction)
	for i, c := range a.Claims {
		if overlaps(guess, termSet(c.Text)) {
			d.Matched = append(d.Matched, i)
		} else {
			d.Missed = append(d.Missed, i)
		}
	}
	corpus := strings.Builder{}
	for _, c := range a.Claims {
		corpus.WriteString(c.Text + "\n")
	}
	for _, it := range citedOrPack(a, pack) {
		corpus.WriteString(it.Evidence.Quote + "\n")
	}
	text := corpus.String()
	for _, l := range evidence.ExtractLiterals(prediction) {
		if evidence.Verify(l.Text, text).OK {
			d.Found = append(d.Found, l.Text)
		} else {
			d.Wrong = append(d.Wrong, l.Text)
		}
	}
	return d
}

// termSet is every search term of a text's concepts plus its literals.
func termSet(text string) map[string]bool {
	out := map[string]bool{}
	for _, c := range Concepts(text, nil) {
		for _, t := range c.Terms {
			out[strings.ToLower(t)] = true
		}
	}
	for _, l := range evidence.ExtractLiterals(text) {
		out[strings.ToLower(l.Norm)] = true
	}
	return out
}

func overlaps(a, b map[string]bool) bool {
	for k := range a {
		if b[k] {
			return true
		}
	}
	return false
}

// citedOrPack: the evidence the claims cite, or the whole pack without claims.
func citedOrPack(a Answer, pack Pack) []Item {
	if len(a.Claims) == 0 {
		return pack.Items
	}
	var out []Item
	for _, c := range a.Claims {
		for _, ce := range c.Evidence {
			if it, ok := pack.Find(ce.Ref); ok {
				out = append(out, it)
			}
		}
	}
	return out
}

// recordPrediction stores the diff as a learning event (kind prediction_diff).
func recordPrediction(ctx context.Context, db evidence.DB, workspaceID string, t Turn, d PredictionDiff) error {
	payload, err := json.Marshal(map[string]any{
		"question": t.Question, "prediction": t.Prediction, "mode": t.Answer.Mode, "diff": d,
		"counts": map[string]int{"matched": len(d.Matched), "missed": len(d.Missed), "wrong": len(d.Wrong)},
	})
	if err != nil {
		return err
	}
	_, err = db.ExecContext(ctx, `INSERT INTO learning_events (workspace_id, kind, ref_id, payload_json, at) VALUES (?, 'prediction_diff', ?, ?, ?)`,
		workspaceID, t.ID, string(payload), id.Now())
	return err
}
