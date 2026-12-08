package policy

import "strings"

// Lookup keys: `const exists = await repo.findOneBy({ username })` then
// `if (!isEmpty(exists)) throw …` refuses when a record with the same
// username is there. The check alone says only "exists"; the lookup above it
// says what has to be the same, so the title can say it.

// lookupQueryWords are option names of a query call, not fields (where, select …).
var lookupQueryWords = set("where select include relations order orderBy take skip limit offset cache lock withDeleted")

// lookupKeys reads the fields and the record kind of the lookup a condition
// checks: the variables the condition reads, declared earlier in the same
// function from a call. nil when there is none.
func (s *scanner) lookupKeys(cond, at int) (keys []string, entity string) {
	fn := s.enclosingFuncNode(at)
	if fn < 0 {
		return nil, ""
	}
	names := map[string]bool{}
	s.t.Walk(cond, func(j int) bool {
		if s.kind(j) == "identifier" {
			names[s.text(j)] = true
		}
		return true
	})
	line := s.line(at)
	s.t.Walk(fn, func(j int) bool {
		if len(keys) > 0 {
			return false
		}
		if s.kind(j) != "variable_declarator" || s.line(j) >= line {
			return true
		}
		n, v := s.field(j, "name"), s.field(j, "value")
		if n < 0 || v < 0 || !names[s.text(n)] {
			return true
		}
		keys, entity = s.queryFields(v)
		return false
	})
	return keys, entity
}

// queryFields: the fields a query call matches on — `{ username }`,
// `{ where: { email } }`, `eq(users.email, email)` — and the record kind
// (this.userRepository → user, from(users) → user).
func (s *scanner) queryFields(v int) (keys []string, entity string) {
	seen := map[string]bool{}
	addKey := func(k string) {
		if k != "" && !lookupQueryWords[k] && !seen[k] && len(keys) < 3 {
			seen[k] = true
			keys = append(keys, k)
		}
	}
	s.t.Walk(v, func(j int) bool {
		switch s.kind(j) {
		case "shorthand_property_identifier":
			addKey(s.text(j))
		case "pair":
			if k := s.field(j, "key"); k >= 0 {
				if val := s.field(j, "value"); val >= 0 && s.kind(val) == "object" {
					return true // where: { … } — the fields are inside
				}
				addKey(strings.Trim(s.text(k), `'"`))
			}
			return false
		case "call_expression":
			name, recv := s.calleeName(j)
			switch {
			case name == "eq" || name == "equals":
				if args := s.field(j, "arguments"); args >= 0 {
					if a := s.named(args); len(a) > 0 && s.kind(a[0]) == "member_expression" {
						if p := s.field(a[0], "property"); p >= 0 {
							addKey(s.text(p))
						}
						if o := s.field(a[0], "object"); o >= 0 && entity == "" {
							entity = singular(strings.ToLower(s.text(o)))
						}
					}
				}
			case name == "from" && entity == "":
				if args := s.field(j, "arguments"); args >= 0 {
					if a := s.named(args); len(a) == 1 && s.kind(a[0]) == "identifier" {
						entity = singular(strings.ToLower(s.text(a[0])))
					}
				}
			case entity == "" && strings.HasSuffix(strings.ToLower(recv), "repository"):
				r := recv[strings.LastIndexByte(recv, '.')+1:]
				entity = strings.ToLower(strings.TrimSuffix(strings.TrimSuffix(r, "Repository"), "repository"))
			}
		}
		return true
	})
	if len(keys) == 0 {
		return nil, ""
	}
	return keys, entity
}

// enclosingFuncNode is the function node around i (-1 when none).
func (s *scanner) enclosingFuncNode(i int) int {
	for j := s.parent(i); j >= 0; j = s.parent(j) {
		if isFuncKind(s.kind(j)) {
			return j
		}
	}
	return -1
}

// outerCondition: the condition of the if whose then-branch holds i, in the
// same function ("" when none) — `if (dto.type === 1 && dto.parentId) { …
// if (parent.type === 1) throw … }` reads the inner check under the outer one.
func (s *scanner) outerCondition(i int) string {
	child := i
	for j := s.parent(i); j >= 0; child, j = j, s.parent(j) {
		k := s.kind(j)
		if isFuncKind(k) {
			return ""
		}
		if k == "if_statement" && s.field(j, "consequence") == child {
			if c := s.field(j, "condition"); c >= 0 {
				return s.text(s.unwrap(c))
			}
		}
	}
	return ""
}

// refusalContext adds what a refusal's own condition does not say: the
// constant its message is (throw new ForbiddenException(DEMO_ADMIN_MESSAGE) —
// the message's tests are this rule's), the lookup it checks and the if it
// sits in.
func (s *scanner) refusalContext(sig *Signal, cond, at int) {
	if sig.Effect != "throw" && sig.Effect != EffectDeny {
		return
	}
	for _, m := range reMessageConst.FindAllStringSubmatch(sig.EffectText, -1) {
		sig.Refs = append(sig.Refs, m[1])
	}
	sig.Lookup, sig.Record = s.lookupKeys(cond, at)
	sig.Within = clip(collapse(s.outerCondition(at)), 160)
	sig.StoreKey = s.storeKeyRead(cond, at)
}
