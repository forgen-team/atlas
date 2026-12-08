//go:build punisher

// Package export sends confirmed knowledge cards to punisher as review cards
// (design §4.7, §9.5, D10): policy and term cards (decision when the setting
// says so) become a question/answer pair by a deterministic template, are
// POSTed to punisher's /v1/cards as source kind "external" with the external id
// "atlas:<cardId>", and are recorded in exports. When an exported card leaves
// confirmed (needs_recheck, orphaned, …) a job PATCHes "evidence changed"
// (stale) onto the punisher card, and clears it when the card is confirmed
// again. Without a punisher address the same cards can be downloaded as
// JSON or CSV (the §10 fallback).
package export

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"os"
	"strings"
	"unicode/utf8"

	"github.com/forgen-team/atlas/internal/cards"
	"github.com/forgen-team/atlas/internal/evidence"
)

// Workspace settings keys (settings table).
const (
	SettingPunisherURL     = "export.punisher_url"     // standalone punisher, e.g. http://127.0.0.1:4710
	SettingIncludeDecision = "export.include_decision" // "true" adds decision cards
	SettingAtlasURL        = "export.atlas_url"        // base of the card link sent along (default DefaultAtlasURL)
)

// DefaultAtlasURL is the standalone atlas address used in card links when no setting says otherwise.
const DefaultAtlasURL = "http://127.0.0.1:4720/"

// witemsAppPath is where the Witems shell serves atlas (the app's basePath).
const witemsAppPath = "/apps/atlas"

// DefaultAtlasBase is the atlas address for card links when export.atlas_url
// is unset: in the Witems app mode (ATLAS_WITEMS_ORIGIN, first value) the
// shell's address — a loopback address would point at the reader's own
// machine — otherwise DefaultAtlasURL.
func DefaultAtlasBase() string {
	first, _, _ := strings.Cut(os.Getenv("ATLAS_WITEMS_ORIGIN"), ",")
	if origin := strings.TrimRight(strings.TrimSpace(first), "/"); origin != "" {
		return origin + witemsAppPath
	}
	return DefaultAtlasURL
}

// TargetPunisher is exports.target of cards sent to punisher.
const TargetPunisher = "punisher"

// Punisher card limits (punisher store.CardQuestionMax / CardAnswerMax).
const (
	questionMax = 500
	answerMax   = 2000
)

// ErrNoTarget: no punisher address is configured (use the copy export instead).
var ErrNoTarget = errors.New("punisher 주소가 없습니다: 설정 export.punisher_url 또는 ATLAS_PUNISHER_URL 을 넣거나 복사용 내보내기(GET …/export/cards?format=json|csv)를 쓰세요")

// ErrNotEligible: the card is not a confirmed policy/term(/decision) card with a confirmed claim.
var ErrNotEligible = errors.New("내보낼 수 없는 카드입니다: confirmed 인 policy·term(설정에 따라 decision) 카드만 보냅니다")

// Target is where cards go. Token and UserID are set only in the Witems app mode
// (service call inside the Docker network with X-Internal-Token + X-Internal-User-Id).
type Target struct {
	URL    string
	Token  string
	UserID string
}

// Options are the per-workspace export settings.
type Options struct {
	IncludeDecision bool
	AtlasURL        string
}

// ResolveTarget picks the punisher address: ATLAS_PUNISHER_URL (Witems app
// mode, with WITEMS_INTERNAL_TOKEN and ATLAS_OWNER_USER_ID) over the workspace
// setting export.punisher_url. ErrNoTarget when neither is set.
func ResolveTarget(ctx context.Context, db evidence.DB) (Target, error) {
	if u := strings.TrimSpace(os.Getenv("ATLAS_PUNISHER_URL")); u != "" {
		t := Target{URL: u, Token: os.Getenv("WITEMS_INTERNAL_TOKEN"), UserID: os.Getenv("ATLAS_OWNER_USER_ID")}
		if t.Token == "" || t.UserID == "" {
			return Target{}, errors.New("ATLAS_PUNISHER_URL 에는 WITEMS_INTERNAL_TOKEN 과 ATLAS_OWNER_USER_ID 가 함께 필요합니다")
		}
		return t, nil
	}
	u, err := Setting(ctx, db, SettingPunisherURL)
	if err != nil {
		return Target{}, err
	}
	if u == "" {
		return Target{}, ErrNoTarget
	}
	return Target{URL: u}, nil
}

// LoadOptions reads the export settings of the workspace.
func LoadOptions(ctx context.Context, db evidence.DB) (Options, error) {
	dec, err := Setting(ctx, db, SettingIncludeDecision)
	if err != nil {
		return Options{}, err
	}
	base, err := Setting(ctx, db, SettingAtlasURL)
	if err != nil {
		return Options{}, err
	}
	if base == "" {
		base = DefaultAtlasBase()
	}
	return Options{IncludeDecision: dec == "true", AtlasURL: base}, nil
}

// Setting reads one settings value ("" when unset).
func Setting(ctx context.Context, db evidence.DB, key string) (string, error) {
	var v string
	err := db.QueryRowContext(ctx, `SELECT value FROM settings WHERE key = ?`, key).Scan(&v)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	if err != nil {
		return "", fmt.Errorf("read setting %s: %w", key, err)
	}
	return strings.TrimSpace(v), nil
}

// SetSetting stores one settings value; "" removes it.
func SetSetting(ctx context.Context, db evidence.DB, key, value string) error {
	value = strings.TrimSpace(value)
	if value == "" {
		_, err := db.ExecContext(ctx, `DELETE FROM settings WHERE key = ?`, key)
		return err
	}
	_, err := db.ExecContext(ctx, `INSERT INTO settings (key, value) VALUES (?, ?) ON CONFLICT (key) DO UPDATE SET value = excluded.value`, key, value)
	return err
}

// Out is one card in punisher's terms (also the copy export row).
type Out struct {
	CardID     string `json:"cardId"`
	Kind       string `json:"kind"`
	Title      string `json:"title"`
	ExternalID string `json:"externalId"`
	SourceURL  string `json:"sourceUrl"`
	Front      string `json:"front"`
	Back       string `json:"back"`
}

// ExternalID is the punisher external id of an atlas card.
func ExternalID(cardID string) string { return "atlas:" + cardID }

// kinds lists the exported card kinds.
func kinds(o Options) []string {
	if o.IncludeDecision {
		return []string{"policy", "term", "decision"}
	}
	return []string{"policy", "term"}
}

// Convert turns a card (with claims, from cards.Get) into its punisher card.
// ErrNotEligible unless it is a confirmed card of an exported kind with at least one confirmed claim.
func Convert(c cards.Card, area string, o Options) (Out, error) {
	if c.Status != cards.Confirmed || !contains(kinds(o), c.Kind) {
		return Out{}, ErrNotEligible
	}
	back := Answer(c.Claims)
	if back == "" {
		return Out{}, ErrNotEligible
	}
	return Out{CardID: c.ID, Kind: c.Kind, Title: c.Title, ExternalID: ExternalID(c.ID),
		SourceURL: strings.TrimRight(o.AtlasURL, "/") + "/#/cards?card=" + c.ID,
		Front:     clip(Question(c.Kind, c.Title, area), questionMax), Back: clip(back, answerMax)}, nil
}

// Question is the deterministic question of a card (design §4.7): "<area>: " +
// a kind-specific form of the title. policy: the title as a question
// ("결제: 할인 상한을 넘으면?"); decision: "… — 왜 그렇게 정했나?"; term: "'…' 의 뜻은?".
func Question(kind, title, area string) string {
	t := strings.TrimRight(strings.TrimSpace(title), ".。 ")
	var q string
	switch kind {
	case "term":
		q = "'" + t + "' 의 뜻은?"
	case "decision":
		q = t + " — 왜 그렇게 정했나?"
	default:
		q = t
		if !strings.HasSuffix(q, "?") {
			q += "?"
		}
	}
	if area = strings.TrimSpace(area); area != "" {
		q = area + ": " + q
	}
	return q
}

// Answer is the confirmed claims, one per line, then one line with where the
// first evidence is ("근거: path:10-14 @abc1234", "외 N곳" when there are more).
// "" when no claim is confirmed.
func Answer(claims []cards.Claim) string {
	var lines []string
	var evs []evidence.Evidence
	for _, cl := range claims {
		if cl.Status != cards.Confirmed {
			continue
		}
		lines = append(lines, strings.TrimSpace(cl.Text))
		for _, ce := range cl.Evidence {
			evs = append(evs, ce.Evidence)
		}
	}
	if len(lines) == 0 {
		return ""
	}
	if len(evs) > 0 {
		loc := "근거: " + Location(evs[0])
		if len(evs) > 1 {
			loc += fmt.Sprintf(" 외 %d곳", len(evs)-1)
		}
		lines = append(lines, loc)
	}
	return strings.Join(lines, "\n")
}

// Location is a one-line, human-openable place of an evidence.
func Location(ev evidence.Evidence) string { return evidence.LocationText(ev) }

func contains(list []string, s string) bool {
	for _, x := range list {
		if x == s {
			return true
		}
	}
	return false
}

func clip(s string, n int) string {
	if utf8.RuneCountInString(s) <= n {
		return s
	}
	return string([]rune(s)[:n-1]) + "…"
}

// areaName reads the card's area name ("" when none).
func areaName(ctx context.Context, db evidence.DB, areaID string) (string, error) {
	if areaID == "" {
		return "", nil
	}
	var name string
	err := db.QueryRowContext(ctx, `SELECT name FROM areas WHERE id = ?`, areaID).Scan(&name)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	return name, err
}

// Eligible lists the cards that would be exported, converted.
func Eligible(ctx context.Context, db evidence.DB, o Options) ([]Out, error) {
	var out []Out
	for _, k := range kinds(o) {
		list, err := cards.List(ctx, db, cards.Filter{Kind: k, Status: cards.Confirmed, Limit: 10000})
		if err != nil {
			return nil, err
		}
		for _, c := range list {
			o1, err := load(ctx, db, c.ID, o)
			if errors.Is(err, ErrNotEligible) {
				continue
			}
			if err != nil {
				return nil, err
			}
			out = append(out, o1)
		}
	}
	return out, nil
}

// load reads a card with claims and converts it.
func load(ctx context.Context, db evidence.DB, cardID string, o Options) (Out, error) {
	c, err := cards.Get(ctx, db, cardID)
	if err != nil {
		return Out{}, err
	}
	area, err := areaName(ctx, db, c.AreaID)
	if err != nil {
		return Out{}, err
	}
	return Convert(c, area, o)
}
