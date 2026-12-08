package policy

import (
	"regexp"
	"strings"
)

// Store keys: `const n = await this.redis.get(`captcha:${to}:limit-day`)`
// then `if (n > LIMIT) throw …` refuses once a count kept in a key-value
// store passes a limit. The count only grows if some code writes that key.
// When nothing in the repository names the key except reads of it, the check
// can never trigger, and the card says the rule is not enforced (B4 r8 #11:
// the daily limit read two keys nobody writes).

// storeReadCalls are the store calls that read a key's value.
var storeReadCalls = set("get hget")

// reKeySub: a template substitution, a key's variable part.
var reKeySub = regexp.MustCompile(`\$\{[^}]*\}`)

// storeKey normalizes a string or template literal that looks like a store
// key — words joined by ':' — with every substitution as '*':
// `captcha:${to}:limit-day` → "captcha:*:limit-day". "" when it is not one.
func (s *scanner) storeKey(n int) string {
	k := s.kind(n)
	if k != "string" && k != "template_string" {
		return ""
	}
	t := s.text(n)
	if len(t) < 2 {
		return ""
	}
	t = reKeySub.ReplaceAllString(t[1:len(t)-1], "*")
	if len(t) < 3 || len(t) > 100 || !strings.Contains(t, ":") || strings.Contains(t, "://") || strings.ContainsAny(t, " \t\n") {
		return ""
	}
	if strings.Trim(t, "*:") == "" {
		return ""
	}
	return t
}

// isStoreRead: n is the key argument of a store read (`redis.get(key)`).
func (s *scanner) isStoreRead(n int) bool {
	args := s.parent(n)
	if args < 0 || s.kind(args) != "arguments" {
		return false
	}
	call := s.parent(args)
	if call < 0 || s.kind(call) != "call_expression" {
		return false
	}
	name, recv := s.calleeName(call)
	if recv == "" || !storeReadCalls[strings.ToLower(name)] {
		return false
	}
	a := s.named(args)
	return len(a) > 0 && a[0] == n
}

// onKeyLiteral records a key-like literal that is not a read of it: a write,
// a delete, a constant the key is built from — any place that could store it.
func (s *scanner) onKeyLiteral(i int) {
	if k := s.storeKey(i); k != "" && !s.isStoreRead(i) {
		s.out.keys = append(s.out.keys, k)
	}
}

// storeKeyRead: the store key a condition's variable was read from, declared
// earlier in the same function (`const n = await this.redis.get(key)`).
func (s *scanner) storeKeyRead(cond, at int) string {
	fn := s.enclosingFuncNode(at)
	if fn < 0 {
		return ""
	}
	names := map[string]bool{}
	s.t.Walk(cond, func(j int) bool {
		if s.kind(j) == "identifier" {
			names[s.text(j)] = true
		}
		return true
	})
	line, key := s.line(at), ""
	s.t.Walk(fn, func(j int) bool {
		if key != "" {
			return false
		}
		if s.kind(j) != "variable_declarator" || s.line(j) >= line {
			return true
		}
		n, v := s.field(j, "name"), s.field(j, "value")
		if n < 0 || v < 0 || !names[s.text(n)] {
			return true
		}
		if call := s.unwrapAwait(v); call >= 0 && s.kind(call) == "call_expression" {
			if args := s.field(call, "arguments"); args >= 0 {
				if a := s.named(args); len(a) > 0 && s.isStoreRead(a[0]) {
					key = s.storeKey(a[0])
				}
			}
		}
		return false
	})
	return key
}

// markUnwritten flags the refusals whose store key no code of the same
// repository writes. written: source|key of every key literal outside reads.
func markUnwritten(sigs []Signal, written map[string]bool) {
	for i := range sigs {
		if k := sigs[i].StoreKey; k != "" && !written[sigs[i].Source+"|"+k] {
			sigs[i].Unwritten = true
		}
	}
}
