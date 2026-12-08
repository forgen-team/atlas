package rulepack

import (
	"embed"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
)

//go:embed packs/*.json
var builtinFS embed.FS

var (
	builtinOnce  sync.Once
	builtinPacks []*Pack
	builtinSet   *Set
)

// BuiltinPacks returns the embedded packs (file name order). A broken
// embedded pack is a build defect and panics.
func BuiltinPacks() []*Pack {
	builtinOnce.Do(func() {
		names, err := fs.Glob(builtinFS, "packs/*.json")
		if err != nil {
			panic(err)
		}
		sort.Strings(names)
		for _, n := range names {
			b, err := builtinFS.ReadFile(n)
			if err != nil {
				panic(err)
			}
			p, err := Parse("builtin:"+filepath.Base(n), b)
			if err != nil {
				panic(err)
			}
			builtinPacks = append(builtinPacks, p)
		}
		builtinSet = Merge(builtinPacks)
		remember(builtinSet)
	})
	return builtinPacks
}

// Builtin is the Set of the embedded packs.
func Builtin() *Set {
	BuiltinPacks()
	return builtinSet
}

// Dirs are the user pack folders of a workspace under a data folder: every
// workspace's first, then the workspace's own (later packs win).
func Dirs(dataDir, workspaceID string) []string {
	if dataDir == "" {
		return nil
	}
	out := []string{filepath.Join(dataDir, "rules")}
	if workspaceID != "" {
		out = append(out, filepath.Join(dataDir, "workspaces", workspaceID, "rules"))
	}
	return out
}

// ReadDir reads the *.json packs of a folder (none if it does not exist).
// Every broken pack is reported; the good ones are still returned.
func ReadDir(dir string) ([]*Pack, error) {
	names, err := filepath.Glob(filepath.Join(dir, "*.json"))
	if err != nil {
		return nil, err
	}
	sort.Strings(names)
	var out []*Pack
	var errs []error
	for _, n := range names {
		b, err := os.ReadFile(n)
		if err != nil {
			errs = append(errs, fmt.Errorf("rule pack %s: %w", n, err))
			continue
		}
		p, err := Parse(n, b)
		if err != nil {
			errs = append(errs, err)
			continue
		}
		out = append(out, p)
	}
	return out, errors.Join(errs...)
}

// Load is the Set of the built-in packs plus the user packs of dirs. A user
// pack replaces the pack of the same name read before it.
func Load(dirs ...string) (*Set, error) {
	packs := BuiltinPacks()
	var errs []error
	for _, d := range dirs {
		ps, err := ReadDir(d)
		if err != nil {
			errs = append(errs, err)
		}
		for _, p := range ps {
			packs = replace(packs, p)
		}
	}
	if err := errors.Join(errs...); err != nil {
		return nil, err
	}
	s := Merge(packs)
	remember(s)
	return s, nil
}

func replace(packs []*Pack, p *Pack) []*Pack {
	out := make([]*Pack, 0, len(packs)+1)
	for _, q := range packs {
		if q.Name != p.Name {
			out = append(out, q)
			continue
		}
		p = upgrade(p, q)
	}
	return append(out, p)
}

// upgrade gives a pack of an older schema that replaces old the sections
// its schema cannot hold: schema 1 had the drizzle query ops in the
// extractor, so a schema 1 "drizzle" pack keeps the built-in tableRefs and
// relationalQueries.
func upgrade(p, old *Pack) *Pack {
	if p.Schema >= 2 || old.TableRefs == nil && old.RelationalQuery == nil {
		return p
	}
	up := *p
	up.TableRefs, up.RelationalQuery = old.TableRefs, old.RelationalQuery
	return &up
}

// Framework names seen in every Set loaded by this process, for readers of
// routes.framework (graph, flow, audit) that do not load packs themselves.
var (
	seenMu     sync.RWMutex
	seenServer = map[string]bool{}
	seenScreen = map[string]bool{}
)

func remember(s *Set) {
	seenMu.Lock()
	defer seenMu.Unlock()
	for _, f := range s.ServerFrameworks {
		seenServer[f.Name] = true
	}
	for _, d := range s.Decorators {
		seenServer[d.Framework] = true
	}
	for _, f := range s.ClientFrameworks {
		seenScreen[f.Name] = true
	}
	for _, r := range s.FileRoutes {
		if r.Kind == KindServer {
			seenServer[r.Framework] = true
		} else {
			seenScreen[r.Framework] = true
		}
	}
}

// IsServerFramework reports whether routes.framework value name is a back-end router.
func IsServerFramework(name string) bool {
	Builtin()
	seenMu.RLock()
	defer seenMu.RUnlock()
	return seenServer[name]
}

// ScreenFrameworks are the routes.framework values of client routers (screens), sorted.
func ScreenFrameworks() []string {
	Builtin()
	seenMu.RLock()
	defer seenMu.RUnlock()
	out := make([]string, 0, len(seenScreen))
	for k := range seenScreen {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

// ScreenFrameworksSQL is ScreenFrameworks as a SQL list of string literals: ('a','b').
func ScreenFrameworksSQL() string {
	fws := ScreenFrameworks()
	q := make([]string, len(fws))
	for i, f := range fws {
		q[i] = "'" + strings.ReplaceAll(f, "'", "''") + "'"
	}
	if len(q) == 0 {
		return "('')"
	}
	return "(" + strings.Join(q, ",") + ")"
}
