package extract

import "strings"

// globalTarget is a globally registered component resolved to its symbol.
type globalTarget struct {
	sym    symRef
	fileID int64
}

// linkTemplates turns the component tags of each SFC <template> into
// import edges from the SFC's component symbol to the used component:
// static when the tag is bound in the same SFC (<script setup> import,
// components: {…} registration), name_only when it only matches a global
// app.component('Name', …) registration.
func (l *linker) linkTemplates() error {
	globals, err := l.globalComponents()
	if err != nil {
		return err
	}
	for i, f := range l.facts {
		if len(f.tags) == 0 || len(f.symbols) == 0 || f.symbols[0].kind != "component" {
			continue
		}
		locals := l.templateBindings(i)
		for _, tag := range f.tags {
			if err := l.templateEdge(i, tag, locals, globals); err != nil {
				return err
			}
		}
	}
	return nil
}

// templateBindings maps componentKey → local binding name for file i.
func (l *linker) templateBindings(i int) map[string]string {
	out := map[string]string{}
	for local := range l.bindings[i] {
		out[componentKey(local)] = local
	}
	for name := range l.topSyms[i] {
		if _, ok := out[componentKey(name)]; !ok {
			out[componentKey(name)] = name
		}
	}
	for k, local := range l.facts[i].localComps {
		out[k] = local
	}
	return out
}

func (l *linker) templateEdge(i int, tag tagUse, locals map[string]string, globals map[string][]globalTarget) error {
	name, member, _ := strings.Cut(tag.name, ".") // <Ns.Comp>
	detail := map[string]any{"form": "template", "tag": tag.name}
	if local, ok := locals[componentKey(name)]; ok {
		sym, fileID, ok, err := l.bindingSymbol(i, local, member)
		if err != nil || !ok {
			return err
		}
		l.stats.Templates.Static++
		l.edges = append(l.edges, edgeRow{fromFile: i, fromSym: 0, toFileID: fileID, to: sym,
			kind: "import", certainty: "static", line: tag.line, detail: detail})
		return nil
	}
	gs := globals[componentKey(tag.name)]
	if len(gs) == 0 {
		l.stats.Templates.Unbound++
		return nil
	}
	l.stats.Templates.Global++
	for _, g := range gs {
		l.edges = append(l.edges, edgeRow{fromFile: i, fromSym: 0, toFileID: g.fileID, to: g.sym,
			kind: "import", certainty: "name_only", line: tag.line, detail: detail})
	}
	return nil
}

// bindingSymbol resolves a local name of file i (an import or a top-level
// declaration, optionally .member of a namespace import) to its symbol.
// ok is false for npm packages and unresolved imports.
func (l *linker) bindingSymbol(i int, local, member string) (symRef, int64, bool, error) {
	if b, ok := l.bindings[i][local]; ok {
		if b.res.status != resOK {
			return noSym, 0, false, nil
		}
		name := b.imported
		if b.imported == "*" && member != "" {
			name = member
		}
		s, err := l.exportSym(b.res, name, 0)
		return s, b.res.id, err == nil, err
	}
	if s, ok := l.topSyms[i][local]; ok {
		return symRef{file: i, sym: s}, l.files[i].id, true, nil
	}
	return noSym, 0, false, nil
}

// globalComponents indexes app.component('Name', …) registrations by componentKey.
func (l *linker) globalComponents() (map[string][]globalTarget, error) {
	out := map[string][]globalTarget{}
	for i, f := range l.facts {
		for _, g := range f.globalComps {
			var t globalTarget
			if g.spec != "" {
				r := l.resolve(f.path, g.spec)
				if r.status != resOK {
					continue
				}
				s, err := l.exportSym(r, "default", 0)
				if err != nil {
					return nil, err
				}
				t = globalTarget{sym: s, fileID: r.id}
			} else {
				s, fileID, ok, err := l.bindingSymbol(i, g.local, "")
				if err != nil {
					return nil, err
				}
				if !ok {
					continue
				}
				t = globalTarget{sym: s, fileID: fileID}
			}
			out[componentKey(g.name)] = append(out[componentKey(g.name)], t)
		}
	}
	return out, nil
}
