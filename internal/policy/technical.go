package policy

import (
	"path"
	"regexp"
	"strings"
)

// technical: a branch that guards the code, not a rule a person decides
// (B4 r5 판정). It earns no decision or message points, and a candidate
// made of such branches only ranks below the rules:
//   - a no-op guard that compares two fields of one object (dto.originPath === dto.toPath);
//   - a check of an outside service's object (Stripe product.active) — the
//     service's own state, not the product's rule;
//   - a framework check of metadata or decorators (Reflect, reflector, checkHasMissionMeta);
//   - in an auth guard, a check that compares no role or permission
//     (the route uid with the token uid, a token version, a public flag).
func technical(s Signal, filePath string) bool {
	if s.Kind != SigCondition && s.Kind != SigPermission && s.Kind != SigDateTime {
		return false
	}
	switch {
	case noOpCompare(s.Text):
		return true
	case vendorCode(s.Text, filePath):
		return true
	case reFramework.MatchString(s.Text) || metaSymbol(s.Symbol):
		return true
	case guardFile(filePath, s.Symbol) && !reRoleish.MatchString(s.Text):
		return true
	}
	return false
}

// allTechnical: every non-test rule signal of the candidate is technical.
func allTechnical(c *Candidate) bool {
	n := 0
	for _, s := range c.Signals {
		switch {
		case s.Kind == SigTest || s.Kind == "comment":
			continue
		case !technical(s, c.Path):
			return false
		}
		n++
	}
	return n > 0
}

// technicalWeight: a candidate of technical branches only stays below the rules.
const technicalWeight = -3.0

// reNoOp: a.x === a.y — two fields of the same object.
var reNoOp = regexp.MustCompile(`^[!(\s]*(\w+)\.(\w+)\s*[!=]==?\s*(\w+)\.(\w+)[)\s]*$`)

func noOpCompare(text string) bool {
	m := reNoOp.FindStringSubmatch(collapse(text))
	return m != nil && m[1] == m[3] && m[2] != m[4]
}

// vendorWords: outside services whose objects a branch may check.
var vendorWords = set("stripe paypal braintree paddle lemonsqueezy twilio sendgrid mailgun postmark firebase supabase auth0 clerk openai anthropic slack discord")

func vendorCode(text, filePath string) bool {
	for _, w := range words(filePath) {
		if vendorWords[w] {
			return true
		}
	}
	for _, w := range words(text) {
		if vendorWords[w] {
			return true
		}
	}
	return false
}

var (
	reFramework = regexp.MustCompile(`\b(?:Reflect|reflector|getMetadata|getAllAndOverride|SetMetadata)\b`)
	// reRoleish: a role, a permission or a named constant (Roles.ADMIN, ROOT_ROLE_ID, perms).
	reRoleish = regexp.MustCompile(`(?i:role|perm|admin|root|scope|grant)|\b[A-Z][A-Z0-9_]{2,}\b`)
)

// metaSymbol: checkHasMissionMeta, getMetadata — a function about decorator metadata.
func metaSymbol(symbol string) bool {
	for _, w := range words(symbolName(symbol)) {
		if w == "meta" || w == "metadata" {
			return true
		}
	}
	return false
}

// guardFile: an auth guard or middleware (guards/jwt-auth.guard.ts, canActivate).
func guardFile(filePath, symbol string) bool {
	if symbolName(symbol) == "canActivate" {
		return true
	}
	base := strings.ToLower(path.Base(filePath))
	return strings.Contains(base, ".guard.") || strings.Contains(base, ".middleware.") || strings.Contains(base, ".interceptor.")
}

// validatorFile: a reusable input validator (file.constraint.ts, phone.validator.ts) —
// a form check like a DTO bound, not the rule that uses it.
func validatorFile(filePath string) bool {
	base := strings.ToLower(path.Base(filePath))
	for _, w := range []string{".constraint.", ".constraints.", ".validator.", ".validators.", ".pipe."} {
		if strings.Contains(base, w) {
			return true
		}
	}
	return false
}

func symbolName(symbol string) string {
	if i := strings.LastIndexAny(symbol, "#."); i >= 0 {
		return symbol[i+1:]
	}
	return symbol
}
