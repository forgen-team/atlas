// Package redact is the collection-time filter (design §8.2): paths that are
// never stored (ExcludedPath, ExcludedSize, ExcludedContent) and secret and
// personal-data masking of stored text (Text). Rules are plain tables
// (rules here, piiRules in pii.go); Outbound (outbound.go) re-applies them
// right before a request leaves the machine.
package redact

import (
	"bytes"
	"path"
	"regexp"
	"slices"
	"strings"
)

// Version changes whenever a rule changes; it is part of the snapshot analyzer version.
const Version = "3"

// MaxFileSize is the largest file stored (bytes).
const MaxFileSize = 1 << 20

// Exclusion reasons stored in files.excluded_reason.
const (
	ReasonEnvFile    = "env_file"
	ReasonKeyFile    = "key_file"
	ReasonCredential = "credentials_file"
	ReasonSecrets    = "secrets_file"
	ReasonCertDir    = "cert_dir"
	ReasonDeps       = "dependencies"
	ReasonBuild      = "build_output"
	ReasonBinary     = "binary"
	ReasonMinified   = "minified"
	ReasonTooLarge   = "too_large"
)

var keyExts = set(".pem", ".key", ".p12", ".pfx", ".jks", ".keystore", ".crt", ".cer", ".der")

var binaryExts = set(
	".png", ".jpg", ".jpeg", ".gif", ".webp", ".ico", ".bmp", ".tif", ".tiff", ".heic", ".avif",
	".pdf", ".zip", ".gz", ".tgz", ".tar", ".7z", ".rar", ".bz2", ".xz", ".jar", ".war", ".class",
	".exe", ".dll", ".so", ".dylib", ".a", ".o", ".bin", ".wasm", ".node",
	".woff", ".woff2", ".ttf", ".otf", ".eot",
	".mp3", ".mp4", ".mov", ".avi", ".wav", ".webm", ".m4a", ".ogg",
	".psd", ".ai", ".sketch", ".fig", ".xd",
	".xls", ".xlsx", ".doc", ".docx", ".ppt", ".pptx", ".hwp", ".hwpx",
	".db", ".sqlite", ".sqlite3", ".mdb", ".pyc",
)

var buildDirs = set("dist", "build", ".next", ".nuxt", ".output", ".svelte-kit", "coverage", "__pycache__", ".turbo", ".cache", ".parcel-cache")

var depDirs = set("node_modules", "bower_components", ".yarn", ".pnpm-store")

// ExcludedPath reports whether a repository path (slash separated) must not
// be stored, judging by the path alone.
func ExcludedPath(p string) (reason string, excluded bool) {
	parts := strings.Split(p, "/")
	for _, dir := range parts[:len(parts)-1] {
		d := strings.ToLower(dir)
		switch {
		case depDirs[d]:
			return ReasonDeps, true
		case buildDirs[d]:
			return ReasonBuild, true
		case d == "cert" || d == "certs":
			return ReasonCertDir, true
		}
	}
	base := strings.ToLower(parts[len(parts)-1])
	ext := path.Ext(base)
	switch {
	case base == ".env" || strings.HasPrefix(base, ".env."):
		return ReasonEnvFile, true
	case keyExts[ext]:
		return ReasonKeyFile, true
	case strings.HasPrefix(base, "credentials") && !namedCode(base, "credentials"):
		return ReasonCredential, true
	case strings.HasPrefix(base, "secrets") && !namedCode(base, "secrets"):
		return ReasonSecrets, true
	case binaryExts[ext]:
		return ReasonBinary, true
	case strings.HasSuffix(base, ".min.js") || strings.HasSuffix(base, ".min.css") || ext == ".map":
		return ReasonMinified, true
	}
	return "", false
}

// codeExts are program source: a file of them named after what it handles
// (credentials.controller.ts, secrets_manager.py) is code, not a store of
// secrets; its content still goes through the masking rules.
var codeExts = set(".ts", ".tsx", ".js", ".jsx", ".mjs", ".cjs", ".vue", ".svelte", ".go", ".py", ".rb", ".java", ".kt",
	".kts", ".scala", ".swift", ".rs", ".php", ".cs", ".dart", ".c", ".cc", ".cpp", ".h", ".hpp", ".m", ".ex", ".exs")

// namedCode: base (lower case, starting with word) is a source file whose
// name goes on past word (credentials.controller.ts, credentials-finder.ts);
// credentials.ts itself may be the store and stays out.
func namedCode(base, word string) bool {
	ext := path.Ext(base)
	if !codeExts[ext] {
		return false
	}
	stem := strings.TrimSuffix(base, ext)
	return len(stem) > len(word)
}

// ExcludedSize reports whether a file is too large to store.
func ExcludedSize(size int64) (reason string, excluded bool) {
	if size > MaxFileSize {
		return ReasonTooLarge, true
	}
	return "", false
}

// ExcludedContent reports whether file content looks binary (a NUL byte in
// the first 8KB) or minified (long average line length).
func ExcludedContent(b []byte) (reason string, excluded bool) {
	if bytes.IndexByte(b[:min(len(b), 8000)], 0) >= 0 {
		return ReasonBinary, true
	}
	const minLen, avgLine = 2000, 500
	if len(b) >= minLen && len(b)/(bytes.Count(b, []byte{'\n'})+1) > avgLine {
		return ReasonMinified, true
	}
	return "", false
}

// rule masks the text matched by group (0 = the whole match) of re.
type rule struct {
	kind  string
	re    *regexp.Regexp
	group int
}

// secretWords are the key names whose assigned value is masked.
const secretWords = `[A-Za-z0-9_.-]*(?:password|passwd|pwd|secret|token|api[_-]?key|apikey|access[_-]?key|private[_-]?key|client[_-]?secret|auth[_-]?key)[A-Za-z0-9_]*`

// rules run in order; earlier (more specific) rules win because their output
// is no longer matched by later ones.
var rules = []rule{
	{"private_key", regexp.MustCompile(`-----BEGIN [A-Z0-9 ]*PRIVATE KEY-----[\s\S]*?-----END [A-Z0-9 ]*PRIVATE KEY-----`), 0},
	{"aws_access_key", regexp.MustCompile(`\b(?:AKIA|ASIA|AGPA|AIDA|AROA)[0-9A-Z]{16}\b`), 0},
	{"slack_token", regexp.MustCompile(`\bxox[abposr]-[0-9A-Za-z-]{10,}`), 0},
	{"slack_webhook", regexp.MustCompile(`https://hooks\.slack\.com/services/[A-Za-z0-9/_-]{20,}`), 0},
	{"github_token", regexp.MustCompile(`\b(?:gh[pousr]_[A-Za-z0-9]{36,}|github_pat_[A-Za-z0-9_]{22,})`), 0},
	{"anthropic_key", regexp.MustCompile(`\bsk-ant-[A-Za-z0-9_-]{20,}`), 0},
	{"jwt", regexp.MustCompile(`\beyJ[A-Za-z0-9_-]{8,}\.eyJ[A-Za-z0-9_-]{8,}\.[A-Za-z0-9_-]{8,}`), 0},
	// key = "value" / key: 'value' (code, JSON, YAML with quotes). Values are
	// printable ASCII without spaces, so UI labels ("비밀번호 입력") are left alone.
	{"assigned_secret", regexp.MustCompile(`(?i)\b` + secretWords + `["']?\s*[:=]\s*["']([\x21\x23-\x26\x28-\x7e]{4,})["']`), 1},
	// KEY=value at line start (.env style, shell, properties).
	{"assigned_secret", regexp.MustCompile(`(?im)^\s*(?:export\s+)?` + secretWords + `\s*=\s*([^\s"'#]{4,})`), 1},
}

// Mask is the replacement for a secret of kind.
func Mask(kind string) string { return "«SECRET:" + kind + "»" }

// MaskPII is the replacement for personal data of kind.
func MaskPII(kind string) string { return "«PII:" + kind + "»" }

// Text masks secrets and personal data in s and returns the result, the
// number of masked values and the sorted distinct kinds.
func Text(s string) (out string, n int, kinds []string) {
	out, counts := scan(s)
	for k, c := range counts {
		n += c
		kinds = append(kinds, k)
	}
	slices.Sort(kinds)
	return out, n, kinds
}

// scan runs every rule in order (secrets first, then personal data) and
// returns the masked text with the number of replacements per kind.
func scan(s string) (string, map[string]int) {
	counts := map[string]int{}
	for _, r := range rules {
		var n int
		s, n = apply(s, r.re.FindAllStringSubmatchIndex(s, -1), r.group, Mask(r.kind), isPlaceholder)
		counts[r.kind] += n
	}
	for _, r := range piiRules {
		var n int
		s, n = apply(s, r.matches(s), r.group, MaskPII(r.kind), r.reject)
		counts[r.kind] += n
	}
	for k, n := range counts {
		if n == 0 {
			delete(counts, k)
		}
	}
	return s, counts
}

// isPlaceholder rejects secret candidates that are references or templates.
func isPlaceholder(s string, start, end int) bool { return placeholder(s[start:end]) }

// apply replaces the group of every match that reject (may be nil) lets
// through and returns the new text and the number of replacements.
func apply(s string, matches [][]int, group int, mask string, reject func(s string, start, end int) bool) (string, int) {
	if len(matches) == 0 {
		return s, 0
	}
	var b strings.Builder
	last, n := 0, 0
	for _, m := range matches {
		start, end := m[2*group], m[2*group+1]
		if start < last || (reject != nil && reject(s, start, end)) { // start < last: unmatched group (-1) or overlap
			continue
		}
		b.WriteString(s[last:start])
		b.WriteString(mask)
		last = end
		n++
	}
	b.WriteString(s[last:])
	return b.String(), n
}

// depSpec is a package version or source ("^9.0.2", "~1.2", "npm:x@1",
// "workspace:*"), as in package.json dependencies named like "jsonwebtoken".
var depSpec = regexp.MustCompile(`^(?:[\^~<>=]*v?\d+(?:\.[\dx*]+)*(?:[-+][\w.]+)?|(?:npm|workspace|file|link|git\+https?):\S*)$`)

// plainWord is a short letters-only value ("access", "Bearer", "refresh"):
// an enum or label rather than a secret.
var plainWord = regexp.MustCompile(`^[A-Za-z_-]{1,15}$`)

// placeholder skips values that are references, templates, versions or plain words, not secrets.
func placeholder(v string) bool {
	if depSpec.MatchString(v) || plainWord.MatchString(v) {
		return true
	}
	if strings.HasPrefix(v, "«SECRET:") {
		return true
	}
	// References and code expressions: ${X}, <X>, process.env.X, request.form['x'], f().
	if strings.ContainsAny(v[:1], "$<{%") || strings.ContainsAny(v, "()[];") || strings.Contains(v, "process.env") {
		return true
	}
	l := strings.ToLower(v)
	for _, p := range []string{"changeme", "change_me", "your_", "your-", "example", "placeholder", "xxxx", "****", "dummy", "<", "${"} {
		if strings.Contains(l, p) {
			return true
		}
	}
	return false
}

func set(xs ...string) map[string]bool {
	m := make(map[string]bool, len(xs))
	for _, x := range xs {
		m[x] = true
	}
	return m
}
