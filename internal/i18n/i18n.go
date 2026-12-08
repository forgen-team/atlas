// Package i18n is the CLI's message catalog: every user-facing line is a key
// with an English and a Korean text. The language is `--lang`, then ATLAS_LANG,
// then the POSIX locale (LC_ALL, LC_MESSAGES, LANG), then English (Resolve).
// No external dependency: a key is a fmt format.
package i18n

import (
	"fmt"
	"regexp"
	"slices"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
)

// Lang is an output language.
type Lang string

const (
	English Lang = "en"
	Korean  Lang = "ko"
)

// EnvVar picks the language when --lang is not given.
const EnvVar = "ATLAS_LANG"

// Msg is one catalog entry. Both texts are required (Register panics on an
// empty one), so the English and Korean key sets are the same by construction.
type Msg struct {
	En string
	Ko string
}

var (
	mu      sync.RWMutex
	catalog = map[string]Msg{}
	current atomic.Value // Lang
)

func init() { current.Store(English) }

// Register adds entries; each cli_*.go registers its own from init(), so
// adding a command never edits a shared file. A duplicate key or an empty
// text is a programming error.
func Register(msgs map[string]Msg) {
	mu.Lock()
	defer mu.Unlock()
	for k, m := range msgs {
		if _, dup := catalog[k]; dup {
			panic("i18n: message registered twice: " + k)
		}
		if m.En == "" || m.Ko == "" {
			panic("i18n: message without both texts: " + k)
		}
		catalog[k] = m
	}
}

// Parse reads a language value: "ko", "ko-KR", "ko_KR.UTF-8", "korean" → Korean;
// "en", "en_US", "english" → English. Anything else is not a language.
func Parse(s string) (Lang, bool) {
	s = strings.ToLower(strings.TrimSpace(s))
	switch {
	case s == "ko" || s == "korean" || strings.HasPrefix(s, "ko_") || strings.HasPrefix(s, "ko-") || strings.HasPrefix(s, "ko."):
		return Korean, true
	case s == "en" || s == "english" || strings.HasPrefix(s, "en_") || strings.HasPrefix(s, "en-") || strings.HasPrefix(s, "en."):
		return English, true
	}
	return "", false
}

// localeVars are the POSIX locale variables in their order of precedence: the
// first one set decides the messages' language (LC_ALL overrides the others).
var localeVars = []string{"LC_ALL", "LC_MESSAGES", "LANG"}

// Fallback is the language when nothing at all is set (no flag, no
// ATLAS_LANG, no locale variable). English for the public build; the
// internal Witems build sets Korean (its container sets no locale).
var Fallback = English

// Resolve picks the language: the --lang value, then ATLAS_LANG, then the
// POSIX locale (LC_ALL, LC_MESSAGES, LANG — the first one set decides, so
// LC_ALL=C over LANG=ko_KR.UTF-8 is English), then Fallback (English unless
// the build changes it). A set value that is neither Korean nor English
// (fr_FR, C, POSIX) is English.
func Resolve(flagValue string, getenv func(string) string) Lang {
	if l, ok := Parse(flagValue); ok {
		return l
	}
	if getenv == nil {
		return Fallback
	}
	if l, ok := Parse(getenv(EnvVar)); ok {
		return l
	}
	for _, v := range localeVars {
		if val := strings.TrimSpace(getenv(v)); val != "" {
			if l, ok := Parse(val); ok {
				return l
			}
			return English
		}
	}
	return Fallback
}

// SetLang sets the output language for the process.
func SetLang(l Lang) {
	if l != Korean {
		l = English
	}
	current.Store(l)
}

// Current is the output language.
func Current() Lang { return current.Load().(Lang) }

// T formats the key's text in the current language. An unknown key is
// returned as is (formatted when args are given), so a command registered
// with a plain usage string still prints it.
func T(key string, args ...any) string {
	mu.RLock()
	m, ok := catalog[key]
	mu.RUnlock()
	format := key
	if ok {
		format = m.En
		if Current() == Korean {
			format = m.Ko
		}
	}
	if len(args) == 0 {
		return format
	}
	return fmt.Sprintf(format, args...)
}

// Errorf is fmt.Errorf with the key's text (%w wraps as usual).
func Errorf(key string, args ...any) error {
	mu.RLock()
	m, ok := catalog[key]
	mu.RUnlock()
	format := key
	if ok {
		format = m.En
		if Current() == Korean {
			format = m.Ko
		}
	}
	return fmt.Errorf(format, args...)
}

// Keys lists the registered keys, sorted.
func Keys() []string {
	mu.RLock()
	defer mu.RUnlock()
	out := make([]string, 0, len(catalog))
	for k := range catalog {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

// Lookup returns a key's entry.
func Lookup(key string) (Msg, bool) {
	mu.RLock()
	defer mu.RUnlock()
	m, ok := catalog[key]
	return m, ok
}

var verb = regexp.MustCompile(`%(\[\d+\])?[-+# 0]*(\d+|\*)?(\.(\d+|\*))?[a-zA-Z%]`)

// Verbs lists a format's verbs, sorted (so a translation may reorder them
// with explicit indexes, %[2]s, but not drop or change one).
func Verbs(format string) []string {
	out := verb.FindAllString(format, -1)
	for i, v := range out {
		out[i] = regexp.MustCompile(`^%\[\d+\]`).ReplaceAllString(v, "%")
	}
	slices.Sort(out)
	return out
}

// Problems lists catalog entries whose English and Korean texts take
// different fmt verbs (a missing %d prints "%!d(MISSING)").
func Problems() []string {
	var out []string
	for _, k := range Keys() {
		m, _ := Lookup(k)
		if !slices.Equal(Verbs(m.En), Verbs(m.Ko)) {
			out = append(out, fmt.Sprintf("%s: en %v ≠ ko %v", k, Verbs(m.En), Verbs(m.Ko)))
		}
	}
	return out
}
