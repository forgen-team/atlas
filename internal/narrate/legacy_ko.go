package narrate

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"strings"

	"github.com/forgen-team/atlas/internal/llm"
	"github.com/forgen-team/atlas/internal/verify"
)

// Korean workspaces made before the English template keep the cache keys they
// had (narrate-1 / journey-2 / area-draft-1): their stored narrations were
// written in Korean from Korean prompts, so a key computed from the new
// template would send every target again for the same Korean answer. The
// keys are computed exactly as before — the old version, the old Korean
// prompt text and the old Korean user-message labels — while what is sent is
// the current template filled for ko. A Korean workspace then narrates again
// only when its input changes.
//
// Only the witems build carries the old prompt texts (legacy_ko_witems.go):
// those workspaces exist only there. Without them a Korean workspace uses
// the current keys.

const (
	legacyKoPromptVersion          = "narrate-1"
	legacyKoJourneyPromptVersion   = "journey-2"
	legacyKoAreaDraftPromptVersion = "area-draft-1"
)

// The old Korean prompt texts by point; empty in a build without them.
var (
	legacyKoTasks           = map[llm.Point]string{}
	legacyKoJourneySystem   string
	legacyKoAreaDraftSystem string
)

// legacyKoPrompt renders the user message with the narrate-1 Korean labels
// (prompt with "대상 N개", "참고(인용 불가)", "근거").
func legacyKoPrompt(units []*unit, p *verify.Pack) string {
	text := prompt(units, p)
	text = strings.Replace(text, fmt.Sprintf("%d target(s).\n", len(units)), fmt.Sprintf("대상 %d개.\n", len(units)), 1)
	text = strings.ReplaceAll(text, "\nReference (do not cite):\n", "\n참고(인용 불가):\n")
	return strings.ReplaceAll(text, "\nEvidence:\n", "\n근거:\n")
}

func legacyHash(parts ...string) string {
	sum := sha256.Sum256([]byte(strings.Join(parts, "\x00")))
	return hex.EncodeToString(sum[:])
}

// legacyKoInputHash is inputHash of narrate-1; ok is false without the old text.
func legacyKoInputHash(sp *spec, model string, u *unit) (string, bool) {
	task, ok := legacyKoTasks[sp.point]
	if !ok {
		return "", false
	}
	text := legacyKoPrompt([]*unit{u}, &verify.Pack{})
	u.refs = nil
	return legacyHash(legacyKoPromptVersion, string(sp.point), model, task, text), true
}

// legacyKoJourneyHash is journeyInput.hash of journey-2.
func legacyKoJourneyHash(model, text string) (string, bool) {
	if legacyKoJourneySystem == "" {
		return "", false
	}
	return legacyHash(legacyKoJourneyPromptVersion, string(JourneyPoint), model, legacyKoJourneySystem, text), true
}

// legacyKoAreaDraftHash is draftInput.hash of area-draft-1.
func legacyKoAreaDraftHash(model, text string) (string, bool) {
	if legacyKoAreaDraftSystem == "" {
		return "", false
	}
	return legacyHash(legacyKoAreaDraftPromptVersion, string(AreaDraftPoint), model, legacyKoAreaDraftSystem, text), true
}
