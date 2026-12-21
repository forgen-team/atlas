// Package outlang is the language AI output is written in (every LLM usage
// point: ask, narrate L1–L5·L8, journeys L9, impact L7, eval drafts).
//
// Prompts are one English template each. The language enters in one place
// (Directive) plus short per-language fragments (examples, length limits,
// Korean style rules such as 해요체 only for ko) picked with Pick. The
// citation checks (evidence ids, verbatim numbers and identifiers) do not
// depend on the language.
//
// Where it comes from, first match wins:
//  1. ATLAS_OUTPUT_LANG (en | ko; any other value is ignored),
//  2. the workspace setting output.language,
//  3. Unset (ko) — a workspace created before the setting existed keeps the
//     Korean output it always had; nothing stored is rewritten. New
//     workspaces get NewWorkspace (en, or the CLI language) written when
//     they are created.
package outlang

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"os"
	"strings"
	"unicode"
)

// Lang is an output language code.
type Lang string

// Languages.
const (
	EN Lang = "en"
	KO Lang = "ko"
)

// Key is the workspace settings key (table settings).
const Key = "output.language"

// EnvVar overrides the workspace setting when it holds a known language.
const EnvVar = "ATLAS_OUTPUT_LANG"

// NewWorkspace is written into every workspace when it is created: English,
// or the CLI's language (cmd/atlas sets it from --lang, ATLAS_LANG and the
// locale before any workspace is made).
var NewWorkspace = EN

// Unset is the language of a workspace without the setting: one made before
// the setting existed, whose stored narration is Korean.
const Unset = KO

// Sources of the language in use.
const (
	SourceEnv     = "env"
	SourceStored  = "stored"
	SourceDefault = "default"
)

// Getenv reads ATLAS_OUTPUT_LANG (a variable for tests).
var Getenv = os.Getenv

// ErrInvalid: not a known language.
var ErrInvalid = errors.New("output language must be en or ko")

// Parse reads "en" / "ko" (case and spaces ignored).
func Parse(s string) (Lang, error) {
	switch l := Lang(strings.ToLower(strings.TrimSpace(s))); l {
	case EN, KO:
		return l, nil
	}
	return "", fmt.Errorf("%w (got %q)", ErrInvalid, s)
}

// Name is the language as a prompt names it.
func (l Lang) Name() string {
	if l == KO {
		return "Korean (한국어)"
	}
	return "English"
}

// Directive is the one output-language line every system prompt carries.
// JSON keys, ids, code identifiers, numbers and quotes are not translated:
// the checks look for them verbatim in the evidence.
func (l Lang) Directive() string {
	return "Write the output in " + l.Name() + ". Keep JSON keys, ids (T1, E1, K1, n0), code identifiers, numbers and quotes exactly as they appear in the input, whatever its language."
}

// Pick returns the fragment for l: ko for Korean, en otherwise.
func (l Lang) Pick(en, ko string) string {
	if l == KO {
		return ko
	}
	return en
}

// Fill replaces {language} in a template with the directive and each
// {name} with its fragment for l (pairs: name, en, ko).
func (l Lang) Fill(tmpl string, frags ...string) string {
	args := []string{"{language}", l.Directive()}
	for i := 0; i+2 < len(frags); i += 3 {
		args = append(args, "{"+frags[i]+"}", l.Pick(frags[i+1], frags[i+2]))
	}
	return strings.NewReplacer(args...).Replace(tmpl)
}

// ForQuestion is the language to answer a question in: Korean when the
// question has Hangul in it, the workspace language l otherwise. A person who
// asks in Korean reads the answer in Korean whatever the workspace setting; a
// question of code identifiers only keeps the setting.
func ForQuestion(q string, l Lang) Lang {
	for _, r := range q {
		if unicode.Is(unicode.Hangul, r) {
			return KO
		}
	}
	return l
}

// DB is what Load and Save need from a workspace database.
type DB interface {
	QueryRowContext(ctx context.Context, query string, args ...any) *sql.Row
	ExecContext(ctx context.Context, query string, args ...any) (sql.Result, error)
}

// Resolved is the language in use, where it came from and the stored value.
type Resolved struct {
	Lang   Lang   `json:"lang"`
	Source string `json:"source"`           // env | stored | default
	Stored Lang   `json:"stored,omitempty"` // "" = not set
	Env    Lang   `json:"env,omitempty"`    // ATLAS_OUTPUT_LANG when it is a known language
}

// Setting is the workspace's own language, the environment left out.
func (r Resolved) Setting() Lang {
	if r.Stored != "" {
		return r.Stored
	}
	return Unset
}

// Resolve reads the environment, then the workspace setting.
func Resolve(ctx context.Context, db DB) (Resolved, error) {
	r := Resolved{Lang: Unset, Source: SourceDefault}
	if l, err := Parse(Getenv(EnvVar)); err == nil {
		r.Env = l
	}
	var v string
	err := db.QueryRowContext(ctx, `SELECT value FROM settings WHERE key = ?`, Key).Scan(&v)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return r, fmt.Errorf("outlang: read %s: %w", Key, err)
	}
	if l, perr := Parse(v); err == nil && perr == nil {
		r.Stored, r.Lang, r.Source = l, l, SourceStored
	}
	if r.Env != "" {
		r.Lang, r.Source = r.Env, SourceEnv
	}
	return r, nil
}

// Load is the language AI output is written in for this workspace.
func Load(ctx context.Context, db DB) (Lang, error) {
	r, err := Resolve(ctx, db)
	return r.Lang, err
}

// Save stores the workspace's language.
func Save(ctx context.Context, db DB, l Lang) error {
	if _, err := Parse(string(l)); err != nil {
		return err
	}
	_, err := db.ExecContext(ctx, `INSERT INTO settings (key, value) VALUES (?, ?)
		ON CONFLICT (key) DO UPDATE SET value = excluded.value`, Key, string(l))
	if err != nil {
		return fmt.Errorf("outlang: write %s: %w", Key, err)
	}
	return nil
}

// OfQuestion is the language a question is written in: Korean when it has
// Hangul, English when it has at least two English words outside code
// (backticks), else fallback (the screen's language) — a question of code
// identifiers only says nothing about the reader's language.
func OfQuestion(q string, fallback Lang) Lang {
	words := 0
	inCode := false
	word := 0
	end := func() {
		if word >= 2 {
			words++
		}
		word = 0
	}
	for _, r := range q {
		switch {
		case unicode.Is(unicode.Hangul, r):
			return KO
		case r == '`':
			end()
			inCode = !inCode
		case !inCode && r < unicode.MaxASCII && unicode.IsLetter(r):
			word++
		case !inCode && (unicode.IsSpace(r) || unicode.IsPunct(r)) && r != '_' && r != '.' && r != '#' && r != '/':
			end()
		default:
			word = -1 << 10 // a digit, '_', '.', '#' or '/' inside makes it an identifier
		}
	}
	end()
	if words >= 2 {
		return EN
	}
	return fallback
}
