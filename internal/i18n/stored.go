package i18n

import (
	"regexp"
	"strings"
)

// Some texts are saved where they happen and shown later (a source's
// last_error). Saved by an older version or under the other language, they
// would show in that language. MarkStored lists such keys; Stored re-renders a
// saved text that matches one of their formats (English, Korean or an older
// wording) in the current language (oss-r4 U1, B3: an English server showed
// Korean last errors with the path and git's error in them).
// Only %s and %v verbs are recognized; anything else is returned as is.

type storedForm struct {
	key string
	re  *regexp.Regexp
}

var storedForms []storedForm

// MarkStored registers a key (already in the catalog) whose text is saved,
// with older formats of it that saved texts may still have. A saved text is
// shown again with the key's current format; when that takes fewer values
// than the saved one held, only the leading values are kept (a shorter text
// drops the details the older one carried).
func MarkStored(key string, older ...string) {
	mu.Lock()
	defer mu.Unlock()
	m, ok := catalog[key]
	if !ok {
		panic("i18n: MarkStored of an unknown key " + key)
	}
	for _, f := range append([]string{m.En, m.Ko}, older...) {
		storedForms = append(storedForms, storedForm{key: key, re: formatRegexp(f)})
	}
}

// formatRegexp matches a whole text made by format: each %s/%v becomes a group.
func formatRegexp(format string) *regexp.Regexp {
	q := regexp.QuoteMeta(format)
	q = strings.NewReplacer("%s", "(.*)", "%v", "(.*)").Replace(q)
	return regexp.MustCompile(`(?s)^` + q + `$`)
}

// Stored shows a saved text in the current language (see MarkStored).
func Stored(s string) string {
	mu.RLock()
	forms := storedForms
	mu.RUnlock()
	for _, f := range forms {
		sub := f.re.FindStringSubmatch(s)
		if sub == nil {
			continue
		}
		args := make([]any, 0, len(sub)-1)
		for _, a := range sub[1:] {
			args = append(args, a)
		}
		m, _ := Lookup(f.key)
		if n := len(Verbs(m.En)); n < len(args) { // En and Ko take the same verbs
			args = args[:n]
		}
		return T(f.key, args...)
	}
	return s
}
