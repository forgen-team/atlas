package policy

import (
	"regexp"
	"strings"
)

var (
	schemaRoots   = map[string]bool{"z": true, "yup": true, "Yup": true, "Joi": true, "joi": true}
	schemaMethods = map[string]bool{"min": true, "max": true, "length": true, "regex": true, "matches": true, "gte": true, "lte": true,
		"gt": true, "lt": true, "positive": true, "nonnegative": true, "negative": true, "int": true, "integer": true, "multipleOf": true,
		"nonempty": true, "oneOf": true, "valid": true, "email": true, "pattern": true, "required": true, "enum": true, "nativeEnum": true}
	drizzleChecks  = map[string]bool{"default": true, "notNull": true, "unique": true, "check": true, "primaryKey": true}
	validatorDecos = map[string]bool{"Min": true, "Max": true, "MinLength": true, "MaxLength": true, "Length": true, "IsIn": true,
		"Matches": true, "IsEnum": true, "ArrayMaxSize": true, "ArrayMinSize": true, "IsPositive": true, "Contains": true}
	permissionDecos = map[string]bool{"Roles": true, "Role": true, "Permissions": true, "RequirePermissions": true, "RequireRoles": true,
		"HasRole": true, "HasPermission": true, "Authorize": true, "Auth": true, "Scopes": true}
	rePermCall = regexp.MustCompile(`^(has|check|require|ensure|assert|verify)(Any|All)?(Role|Roles|Permission|Permissions|Authority|Scope|Scopes|Admin|Access)\w*$|^can$`)
	reMsgCall  = regexp.MustCompile(`(?i)^(alert|confirm|toast|notify|notification|showToast|showAlert|showError|showMessage|showConfirm|openAlert|openConfirm|warn|warning|error|info|fire|message|msgBox|messageBox)$`)
	reMsgKey   = regexp.MustCompile(`(?i)^['"]?(message|msg|errorMessage|errMsg|error_message|reason|detail|notice|warning|alertMessage|description)['"]?$`)
	reLogRecv  = regexp.MustCompile(`(?i)(^|\.)(console|logger|log|this\.logger|sentry|Sentry)$`)
	dayjsFns   = map[string]bool{"add": true, "subtract": true, "startOf": true, "endOf": true, "isBefore": true, "isAfter": true,
		"isSameOrBefore": true, "isSameOrAfter": true, "set": true, "setHours": true, "setMinutes": true, "setDate": true}
	dateUnits = map[string]bool{"day": true, "days": true, "d": true, "month": true, "months": true, "M": true, "year": true, "years": true, "y": true,
		"hour": true, "hours": true, "h": true, "minute": true, "minutes": true, "m": true, "week": true, "weeks": true, "w": true, "date": true}
	reDateFns   = regexp.MustCompile(`^(add|sub)(Days|Months|Years|Hours|Minutes|Weeks|BusinessDays)$|^differenceIn\w+$`)
	updateCalls = regexp.MustCompile(`(?i)(update|set|save|insert|create|patch|values|upsert|modify|change)`)
	reTestCall  = map[string]bool{"it": true, "test": true}
	reTodo      = regexp.MustCompile(`(?i)^\s*(TODO|FIXME|HACK|XXX)\b`)
	reDoNot     = regexp.MustCompile(`(?i)(절대|함부로)\s*(수정|변경|삭제|건드리|바꾸|고치|지우)|(건드리|바꾸|수정하|변경하|지우|고치)지\s*(마|말)|(수정|변경|삭제)\s*금지|do\s+not\s+(touch|modify|change|remove|edit)|don'?t\s+(touch|modify|change|remove)`)
)

// calleeName returns the callee's last name and its receiver text.
func (s *scanner) calleeName(call int) (name, recv string) {
	fn := s.field(call, "function")
	if fn < 0 {
		fn = s.field(call, "constructor")
	}
	if fn < 0 {
		return "", ""
	}
	switch s.kind(fn) {
	case "identifier":
		return s.text(fn), ""
	case "member_expression":
		obj, prop := s.field(fn, "object"), s.field(fn, "property")
		if prop >= 0 && obj >= 0 {
			return s.text(prop), s.text(obj)
		}
	}
	return "", ""
}

// onCall dispatches calls: schema chains, permission checks, messages,
// date arithmetic.
func (s *scanner) onCall(i int) {
	name, recv := s.calleeName(i)
	if name == "" || reLogRecv.MatchString(recv) {
		return
	}
	if p := s.parent(i); p < 0 || s.kind(p) != "member_expression" {
		s.onSchemaChain(i)
	}
	switch {
	case rePermCall.MatchString(name):
		if lits := s.literalArgs(i); len(lits) > 0 {
			s.add(Signal{Kind: SigPermission, Name: name, Literals: lits, Effect: "guard"}, i, -1)
		}
	case reMsgCall.MatchString(name):
		s.messageArgs(i, "notice")
	case dayjsFns[name] || reDateFns.MatchString(name):
		s.onDateCall(i, name)
	}
}

// literalArgs are the string / number / enum-member arguments of a call.
func (s *scanner) literalArgs(call int) []string {
	var out []string
	for _, a := range s.args(call) {
		a = s.unwrap(a)
		switch {
		case s.isRuleLiteral(a):
			out = append(out, s.text(a))
		case s.kind(a) == "array":
			for _, e := range s.named(a) {
				if s.isRuleLiteral(s.unwrap(e)) {
					out = append(out, s.text(s.unwrap(e)))
				}
			}
		}
	}
	return out
}

// onSchemaChain reads the outermost call of a z./yup./Joi. chain or a
// drizzle column chain inside a table definition.
func (s *scanner) onSchemaChain(i int) {
	var parts, lits []string
	root := ""
	strong := false
	for c := i; c >= 0 && s.kind(c) == "call_expression"; {
		fn := s.field(c, "function")
		name, _ := s.calleeName(c)
		argText := ""
		if as := s.field(c, "arguments"); as >= 0 {
			argText = collapse(s.text(as))
		}
		if schemaMethods[name] || drizzleChecks[name] {
			strong = strong || s.strongConstraint(name, c)
			parts = append([]string{name + argText}, parts...)
			lits = append(lits, s.literalArgs(c)...)
		}
		if fn < 0 || s.kind(fn) != "member_expression" {
			root = name
			if len(s.args(c)) > 0 {
				lits = append(lits, s.columnOptions(c)...)
			}
			break
		}
		obj := s.field(fn, "object")
		if s.kind(obj) == "identifier" {
			root = s.text(obj)
			break
		}
		c = obj
	}
	if !strong || len(parts) == 0 || !schemaRoots[root] && !s.inTableCall(i) {
		return
	}
	s.add(Signal{Kind: SigSchema, Name: s.pairKey(i), Value: strings.Join(parts, "."), Parts: parts, Literals: lits, Owner: s.declaredIn(i)}, i, -1)
}

// declaredIn is the name of the variable whose value holds node i
// (`const signUpSchema = z.object({ … })` → signUpSchema), "" when none.
func (s *scanner) declaredIn(i int) string {
	for j := s.parent(i); j >= 0; j = s.parent(j) {
		switch s.kind(j) {
		case "variable_declarator":
			if n := s.field(j, "name"); n >= 0 && s.kind(n) == "identifier" {
				return s.text(n)
			}
			return ""
		case "statement_block", "program", "class_body":
			return ""
		}
	}
	return ""
}

// strongConstraint: a constraint with a literal argument (max(20), regex),
// or a schema-only one; drizzle notNull / unique alone are not rules.
func (s *scanner) strongConstraint(name string, c int) bool {
	switch name {
	case "notNull", "unique", "primaryKey", "int", "integer", "email":
		return false
	case "default":
		lits := s.literalArgs(c)
		return len(lits) == 1 && lits[0] != "0" && lits[0] != "''" && lits[0] != `""`
	case "positive", "nonnegative", "negative", "nonempty", "required", "check":
		return true
	}
	return len(s.args(c)) > 0 && (len(s.literalArgs(c)) > 0 || s.kind(s.unwrap(s.args(c)[0])) == "regex")
}

// columnOptions reads `{ length: 20 }` of a drizzle column builder.
func (s *scanner) columnOptions(c int) []string {
	var out []string
	for _, a := range s.args(c) {
		if s.kind(a) != "object" {
			continue
		}
		for _, p := range s.named(a) {
			if k, v := s.field(p, "key"), s.field(p, "value"); k >= 0 && v >= 0 && s.text(k) == "length" {
				out = append(out, s.text(v))
			}
		}
	}
	return out
}

func (s *scanner) inTableCall(i int) bool {
	for j := s.parent(i); j >= 0; j = s.parent(j) {
		if s.kind(j) == "call_expression" {
			name, _ := s.calleeName(j)
			if strings.HasSuffix(name, "Table") {
				return true
			}
		}
	}
	return false
}

// pairKey is the object key (or class field) the value at i belongs to.
func (s *scanner) pairKey(i int) string {
	for j := s.parent(i); j >= 0; j = s.parent(j) {
		switch s.kind(j) {
		case "pair":
			if k := s.field(j, "key"); k >= 0 {
				return strings.Trim(s.text(k), `'"`)
			}
		case "public_field_definition", "variable_declarator":
			if k := s.field(j, "name"); k >= 0 {
				return s.text(k)
			}
		case "statement_block", "program":
			return ""
		}
	}
	return ""
}
