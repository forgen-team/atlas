package extract

import (
	"slices"
	"strings"
	"unicode"
)

// onEntityClass reads a decorated entity class (entities rules, TypeORM) as a
// table: @Entity('users') class User { @PrimaryGeneratedColumn() id: number;
// @Column({ name: 'user_name', nullable: true }) name: string;
// @ManyToOne(() => Org) @JoinColumn({ name: 'org_id' }) org: Org }.
func (a *analyzer) onEntityClass(i int) {
	e := a.rules.Entities
	if e == nil {
		return
	}
	decs := a.decorators(i)
	if p := a.parent(i); p >= 0 && a.kind(p) == "export_statement" {
		decs = append(decs, a.decorators(p)...)
	}
	n := a.field(i, "name")
	body := a.field(i, "body")
	if n < 0 || body < 0 {
		return
	}
	cls := a.text(n)
	td := tableDef{local: cls, line: a.line(i), orm: "entity"}
	found := false
	for _, d := range decs {
		name, arg := a.decoratorCall(d)
		if !slices.Contains(e.ClassDecorators, name) {
			continue
		}
		found = true
		if arg >= 0 {
			if s, ok := a.stringValue(arg); ok {
				td.name = s
			} else if a.kind(arg) == "object" {
				if v, ok := a.objectProps(arg)[e.NameKey]; ok && e.NameKey != "" {
					td.name, _ = a.stringValue(v)
				}
			}
		}
	}
	if !found {
		return
	}
	if td.name == "" {
		td.name = cls
		if e.TableNaming == "snake_case" {
			td.name = snakeCase(cls)
		}
	}
	var fks []column
	var pending []int
	for _, m := range a.named(body) {
		switch a.kind(m) {
		case "decorator":
			pending = append(pending, m)
			continue
		case "public_field_definition":
			if col, fk, ok := a.entityField(m, pending); ok {
				td.columns = append(td.columns, col)
			} else if fk.Name != "" {
				fks = append(fks, fk)
			}
		}
		pending = nil
	}
	for _, fk := range fks {
		merged := false
		for c := range td.columns {
			if col := &td.columns[c]; col.Name == fk.Name || col.DBName == fk.Name {
				col.refLocal, col.refCol = fk.refLocal, fk.refCol
				merged = true
			}
		}
		if !merged {
			td.columns = append(td.columns, fk)
		}
	}
	a.f.tables = append(a.f.tables, td)
}

// entityField reads one decorated field: a column (ok), or the foreign key
// column of an owning relation (fk.Name != "").
func (a *analyzer) entityField(m int, decs []int) (col, fk column, ok bool) {
	e := a.rules.Entities
	if d := a.field(m, "decorator"); d >= 0 {
		decs = append(decs, d)
	}
	for _, c := range a.t.Children(m) {
		if a.kind(c) == "decorator" && !slices.Contains(decs, c) {
			decs = append(decs, c)
		}
	}
	prop := a.text(a.field(m, "name"))
	joinOpts, hasJoin := -1, false
	for _, d := range decs {
		if name, arg := a.decoratorCall(d); name == e.JoinColumn && e.JoinColumn != "" {
			hasJoin, joinOpts = true, arg
		}
	}
	for _, d := range decs {
		name, arg := a.decoratorCall(d)
		if flag, isCol := e.Columns[name]; isCol {
			col = column{Name: prop, NotNull: flag != "nullable", PK: flag == "pk"}
			for _, x := range a.decoratorArgs(d) {
				if s, isStr := a.stringValue(x); isStr && !strings.Contains(name, "Generated") && col.Type == "" {
					col.Type = s
				}
				if a.kind(x) == "object" {
					a.columnOptions(&col, x)
				}
			}
			if col.Type == "" {
				col.Type = a.declaredType(m)
				if col.Type == "" {
					col.Type = a.primitiveType(m)
				}
			}
			if col.PK {
				col.NotNull = true
			}
			return col, column{}, true
		}
		kind, isRel := e.Relations[name]
		if !isRel || kind == "join-column" && !hasJoin {
			continue
		}
		fk = column{refLocal: a.relationTarget(arg), refCol: "id"}
		fk.Name = prop + "Id"
		for _, x := range a.decoratorArgs(d) {
			if a.kind(x) == "object" {
				if v, ok := a.objectProps(x)[e.NullableKey]; ok && a.text(v) == "false" {
					fk.NotNull = true
				}
			}
		}
		if joinOpts >= 0 && a.kind(joinOpts) == "object" {
			props := a.objectProps(joinOpts)
			if v, ok := props[e.NameKey]; ok {
				if s, ok := a.stringValue(v); ok {
					fk.Name = s
				}
			}
			if v, ok := props[e.ReferencedColumn]; ok {
				if s, ok := a.stringValue(v); ok {
					fk.refCol = s
				}
			}
		}
		if fk.refLocal == "" {
			return column{}, column{}, false
		}
		return column{}, fk, false
	}
	return column{}, column{}, false
}

func (a *analyzer) columnOptions(col *column, obj int) {
	e := a.rules.Entities
	for k, v := range a.objectProps(obj) {
		switch {
		case k == e.NameKey && e.NameKey != "":
			col.DBName, _ = a.stringValue(v)
		case k == e.TypeKey && e.TypeKey != "":
			if s, ok := a.stringValue(v); ok {
				col.Type = s
			}
		case k == e.NullableKey && e.NullableKey != "":
			col.NotNull = a.text(v) != "true"
		case k == e.PrimaryKey && e.PrimaryKey != "":
			col.PK = col.PK || a.text(v) == "true"
		}
	}
}

// decoratorArgs are the arguments of a decorator call (none for @X).
func (a *analyzer) decoratorArgs(d int) []int {
	for _, c := range a.named(d) {
		if a.kind(c) == "call_expression" {
			return a.args(c)
		}
	}
	return nil
}

// relationTarget reads the entity of @ManyToOne(() => Org) / ('Org') / (type => Org).
func (a *analyzer) relationTarget(arg int) string {
	if arg < 0 {
		return ""
	}
	if s, ok := a.stringValue(arg); ok {
		return s
	}
	if a.isFunc(arg) {
		b := a.field(arg, "body")
		for b >= 0 && a.kind(b) == "parenthesized_expression" {
			inner := a.named(b)
			if len(inner) != 1 {
				return ""
			}
			b = inner[0]
		}
		if b >= 0 && a.kind(b) == "identifier" {
			return a.text(b)
		}
	}
	return ""
}

// primitiveType is a field's predefined type annotation (string, number …).
func (a *analyzer) primitiveType(m int) string {
	ta := a.field(m, "type")
	if ta < 0 {
		return ""
	}
	for _, c := range a.named(ta) {
		if a.kind(c) == "predefined_type" {
			return a.text(c)
		}
	}
	return ""
}

// snakeCase: UserProfile → user_profile (TypeORM's default table name).
func snakeCase(s string) string {
	var b strings.Builder
	rs := []rune(s)
	for i, r := range rs {
		if unicode.IsUpper(r) {
			if i > 0 && (unicode.IsLower(rs[i-1]) || i+1 < len(rs) && unicode.IsLower(rs[i+1]) && unicode.IsUpper(rs[i-1])) {
				b.WriteByte('_')
			}
			b.WriteRune(unicode.ToLower(r))
			continue
		}
		b.WriteRune(r)
	}
	return b.String()
}

// collectRepos reads, before the main walk, which locals and fields hold a
// repository of which entity: Repository<User> annotations,
// @InjectRepository(User) parameters and getRepository(User) values.
func (a *analyzer) collectRepos() {
	r := a.rules.Repositories
	if r == nil {
		return
	}
	a.repoLocals, a.repoFields = map[ownedName]string{}, map[string]string{}
	for i := range a.t.Nodes {
		switch a.kind(i) {
		case "variable_declarator":
			name := a.field(i, "name")
			if name < 0 || a.kind(name) != "identifier" {
				continue
			}
			owner := a.owner[i]
			if a.symNode[i] >= 0 {
				owner = -1
			}
			if ent := a.repoEntity(i); ent != "" {
				a.repoLocals[ownedName{owner, a.text(name)}] = ent
			}
		case "required_parameter", "optional_parameter":
			pat := a.field(i, "pattern")
			if pat < 0 || a.kind(pat) != "identifier" {
				continue
			}
			ent := a.repoEntity(i)
			for _, d := range a.decorators(i) {
				if name, arg := a.decoratorCall(d); slices.Contains(r.InjectDecorators, name) && arg >= 0 && a.kind(arg) == "identifier" {
					ent = a.text(arg)
				}
			}
			if ent == "" {
				continue
			}
			a.repoLocals[ownedName{a.owner[i], a.text(pat)}] = ent
			if cls := a.classOf(a.owner[i]); cls != "" {
				a.repoFields[cls+"."+a.text(pat)] = ent // parameter property, or assigned to this.x of the same name
			}
		case "public_field_definition":
			if cls := a.classOf(a.owner[i]); cls != "" {
				if ent := a.repoEntity(i); ent != "" {
					a.repoFields[cls+"."+a.text(a.field(i, "name"))] = ent
				}
			}
		case "assignment_expression":
			l, v := a.field(i, "left"), a.field(i, "right")
			if o, prop, ok := a.memberParts(l); ok && a.kind(o) == "this" && v >= 0 {
				if ent := a.factoryEntity(v); ent != "" {
					if cls := a.classOf(a.owner[i]); cls != "" {
						a.repoFields[cls+"."+prop] = ent
					}
				}
			}
		}
	}
}

// repoEntity: the entity of a declarator / parameter / field typed
// Repository<User> or valued getRepository(User).
func (a *analyzer) repoEntity(i int) string {
	if ta := a.field(i, "type"); ta >= 0 {
		for _, c := range a.named(ta) {
			if a.kind(c) != "generic_type" {
				continue
			}
			n, targs := a.field(c, "name"), a.field(c, "type_arguments")
			if n < 0 || targs < 0 || !slices.Contains(a.rules.Repositories.Types, a.text(n)) {
				continue
			}
			for _, t := range a.named(targs) {
				if a.kind(t) == "type_identifier" {
					return a.text(t)
				}
			}
		}
	}
	if v := a.field(i, "value"); v >= 0 {
		return a.factoryEntity(v)
	}
	return ""
}

// factoryEntity: getRepository(User) / ds.getRepository(User) (also awaited) → "User".
func (a *analyzer) factoryEntity(v int) string {
	for a.kind(v) == "await_expression" || a.kind(v) == "parenthesized_expression" || a.kind(v) == "as_expression" {
		inner := a.named(v)
		if len(inner) == 0 {
			return ""
		}
		v = inner[0]
	}
	if a.kind(v) != "call_expression" {
		return ""
	}
	fn := a.callee(v)
	name := ""
	switch {
	case fn < 0:
		return ""
	case a.kind(fn) == "identifier":
		name = a.text(fn)
	default:
		_, prop, ok := a.memberParts(fn)
		if !ok {
			return ""
		}
		name = prop
	}
	if !slices.Contains(a.rules.Repositories.Factories, name) {
		return ""
	}
	if as := a.args(v); len(as) > 0 && a.kind(as[0]) == "identifier" {
		return a.text(as[0])
	}
	return ""
}

// repoCall records an entity's table use by a repository / manager /
// active record call (repositories rules).
func (a *analyzer) repoCall(i, fn int) {
	r := a.rules.Repositories
	if r == nil {
		return
	}
	o, prop, ok := a.memberParts(fn)
	if !ok {
		return
	}
	op, ok := r.Ops[prop]
	if !ok {
		return
	}
	ent := ""
	switch a.kind(o) {
	case "call_expression":
		ent = a.factoryEntity(o)
	case "identifier":
		n := a.text(o)
		if e, ok := a.repoLocals[ownedName{a.owner[i], n}]; ok {
			ent = e
		} else if e, ok := a.repoLocals[ownedName{-1, n}]; ok {
			ent = e
		} else if r.ActiveRecord && (a.imported[n] || a.topLevel[n]) && n != "" && unicode.IsUpper([]rune(n)[0]) {
			ent = n // resolved only if it binds an entity class
		}
	case "member_expression":
		if obj, p, ok := a.memberParts(o); ok && a.kind(obj) == "this" {
			ent = a.repoFields[a.classOf(a.owner[i])+"."+p]
		}
	}
	if ent == "" && slices.Contains(r.Managers, a.lastName(o)) {
		if as := a.args(i); len(as) > 0 && a.kind(as[0]) == "identifier" {
			ent = a.text(as[0])
		}
	}
	if ent != "" {
		a.f.entityUses = append(a.f.entityUses, tableStr{name: ent, op: op, line: a.line(i), sym: a.owner[i]})
	}
}

// lastName is the identifier or the last property of a receiver (this.prisma → prisma).
func (a *analyzer) lastName(o int) string {
	switch a.kind(o) {
	case "identifier":
		return a.text(o)
	case "member_expression":
		if _, p, ok := a.memberParts(o); ok {
			return p
		}
	}
	return ""
}

// modelCall records prisma.<model>.<op>() (modelClients rules).
func (a *analyzer) modelCall(i, fn int) {
	mc := a.rules.ModelClients
	if mc == nil {
		return
	}
	o, prop, ok := a.memberParts(fn)
	if !ok {
		return
	}
	op, ok := mc.Ops[prop]
	if !ok {
		return
	}
	client, model, ok := a.memberParts(o)
	if !ok || !slices.Contains(mc.Receivers, a.lastName(client)) {
		return
	}
	a.f.modelUses = append(a.f.modelUses, tableStr{name: model, op: op, line: a.line(i), sym: a.owner[i]})
}
