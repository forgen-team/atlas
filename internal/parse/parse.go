// Package parse runs tree-sitter (TypeScript/TSX grammars compiled to WASM,
// executed by wazero) and returns flattened syntax trees. Pure Go, no CGO.
// The wasm is built by scripts/build-grammars.sh; see GRAMMARS.md.
package parse

import (
	"context"
	_ "embed"
	"encoding/binary"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"sync"

	"github.com/tetratelabs/wazero"
	"github.com/tetratelabs/wazero/api"
	"github.com/tetratelabs/wazero/imports/wasi_snapshot_preview1"
)

//go:embed grammars.wasm
var grammarsWasm []byte

// Lang selects a grammar. Values match the language index in wasm/helper.c.
type Lang int

const (
	TS  Lang = iota // tree-sitter-typescript "typescript"
	TSX             // tree-sitter-typescript "tsx" (also used for plain JS/JSX)
)

func (l Lang) String() string {
	if l == TSX {
		return "tsx"
	}
	return "typescript"
}

// LangForPath picks the grammar from the file extension. .vue returns false:
// split it with VueScripts first.
func LangForPath(path string) (Lang, bool) {
	switch strings.ToLower(filepath.Ext(path)) {
	case ".ts", ".mts", ".cts":
		return TS, true
	case ".tsx", ".js", ".jsx", ".mjs", ".cjs":
		return TSX, true
	}
	return 0, false
}

const recWords = 7 // uint32 words per node record, see wasm/helper.c

type nameTable struct{ symbols, fields []string }

// The runtime, compiled module and name tables are shared by every Pool and
// live for the process lifetime.
var (
	engineOnce sync.Once
	engineRT   wazero.Runtime
	engineMod  wazero.CompiledModule
	engineTabs [2]nameTable
	engineErr  error
)

func initEngine() error {
	engineOnce.Do(func() {
		ctx := context.Background()
		engineRT = wazero.NewRuntime(ctx)
		if _, err := wasi_snapshot_preview1.Instantiate(ctx, engineRT); err != nil {
			engineErr = fmt.Errorf("parse: wasi: %w", err)
			return
		}
		engineMod, engineErr = engineRT.CompileModule(ctx, grammarsWasm)
		if engineErr != nil {
			engineErr = fmt.Errorf("parse: compile grammars.wasm: %w", engineErr)
			return
		}
		engineErr = loadNameTables(ctx)
	})
	return engineErr
}

func loadNameTables(ctx context.Context) (err error) {
	in, err := newInstance(ctx)
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, in.close()) }()
	for lang := range engineTabs {
		syms, err := in.readNames(ctx, "atlas_symbol_count", "atlas_symbol_name", lang, 0)
		if err != nil {
			return err
		}
		fields, err := in.readNames(ctx, "atlas_field_count", "atlas_field_name", lang, 1)
		if err != nil {
			return err
		}
		engineTabs[lang] = nameTable{symbols: syms, fields: append([]string{""}, fields...)}
	}
	return nil
}

// instance is one wasm module instance with its own memory; used by one goroutine at a time.
type instance struct {
	mod                     api.Module
	alloc, free, parse, buf api.Function
}

func newInstance(ctx context.Context) (*instance, error) {
	mod, err := engineRT.InstantiateModule(ctx, engineMod,
		wazero.NewModuleConfig().WithName("").WithStartFunctions("_initialize"))
	if err != nil {
		return nil, fmt.Errorf("parse: instantiate: %w", err)
	}
	return &instance{mod: mod,
		alloc: mod.ExportedFunction("atlas_alloc"), free: mod.ExportedFunction("atlas_free"),
		parse: mod.ExportedFunction("atlas_parse"), buf: mod.ExportedFunction("atlas_buf")}, nil
}

func (in *instance) close() error {
	if err := in.mod.Close(context.Background()); err != nil {
		return fmt.Errorf("parse: close instance: %w", err)
	}
	return nil
}

// readNames reads ids first..first+count-1 of a name table (symbols start at 0, fields at 1).
func (in *instance) readNames(ctx context.Context, countFn, nameFn string, lang, first int) ([]string, error) {
	r, err := in.mod.ExportedFunction(countFn).Call(ctx, uint64(lang))
	if err != nil {
		return nil, fmt.Errorf("parse: %s: %w", countFn, err)
	}
	names := make([]string, r[0])
	name := in.mod.ExportedFunction(nameFn)
	for i := range names {
		p, err := name.Call(ctx, uint64(lang), uint64(i+first))
		if err != nil {
			return nil, fmt.Errorf("parse: %s: %w", nameFn, err)
		}
		names[i] = in.cString(uint32(p[0]))
	}
	return names, nil
}

func (in *instance) cString(ptr uint32) string {
	if ptr == 0 {
		return ""
	}
	mem := in.mod.Memory()
	var b []byte
	for i := ptr; ; i++ {
		c, ok := mem.ReadByte(i)
		if !ok || c == 0 {
			return string(b)
		}
		b = append(b, c)
	}
}

// run parses src and returns a view of the record buffer (valid until the next call).
func (in *instance) run(ctx context.Context, lang Lang, src []byte) ([]byte, error) {
	r, err := in.alloc.Call(ctx, uint64(len(src)+1))
	if err != nil {
		return nil, fmt.Errorf("parse: alloc: %w", err)
	}
	if r[0] == 0 {
		return nil, fmt.Errorf("parse: wasm out of memory (%d bytes)", len(src))
	}
	ptr := r[0]
	if !in.mod.Memory().Write(uint32(ptr), src) {
		return nil, errors.New("parse: source write out of range")
	}
	r, err = in.parse.Call(ctx, uint64(lang), ptr, uint64(len(src)))
	if err != nil {
		return nil, fmt.Errorf("parse: atlas_parse: %w", err)
	}
	n := uint32(r[0])
	if _, err := in.free.Call(ctx, ptr); err != nil {
		return nil, fmt.Errorf("parse: free: %w", err)
	}
	if n == 0xFFFFFFFF {
		return nil, errors.New("parse: tree-sitter failed (out of memory?)")
	}
	b, err := in.buf.Call(ctx)
	if err != nil {
		return nil, fmt.Errorf("parse: atlas_buf: %w", err)
	}
	raw, ok := in.mod.Memory().Read(uint32(b[0]), n*recWords*4)
	if !ok {
		return nil, errors.New("parse: record read out of range")
	}
	return raw, nil
}

// decode copies wasm records into Nodes; names point into the shared tables.
func decode(raw []byte, tab *nameTable) ([]Node, error) {
	nodes := make([]Node, len(raw)/(recWords*4))
	for i := range nodes {
		w := raw[i*recWords*4:]
		u := func(k int) uint32 { return binary.LittleEndian.Uint32(w[k*4:]) }
		head, field := u(0), u(1)
		sym, flags := head&0xFFFF, head>>16
		n := &nodes[i]
		switch {
		case sym == 0xFFFF:
			n.Kind = "ERROR"
		case int(sym) < len(tab.symbols):
			n.Kind = tab.symbols[sym]
		default:
			return nil, fmt.Errorf("parse: unknown symbol %d", sym)
		}
		if int(field) >= len(tab.fields) {
			return nil, fmt.Errorf("parse: unknown field %d", field)
		}
		n.Field = tab.fields[field]
		n.Start, n.End, n.StartRow, n.EndRow = u(2), u(3), u(4), u(5)
		n.Parent = int32(u(6)) // 0xFFFFFFFF → -1
		n.Named, n.IsError, n.IsMissing, n.Extra = flags&1 != 0, flags&2 != 0, flags&4 != 0, flags&8 != 0
	}
	return nodes, nil
}

// Pool hands out wasm instances to concurrent Parse calls. Safe for use by
// multiple goroutines; at most n parses run at once.
type Pool struct {
	idle chan *instance // nil entries are slots whose instance must be (re)created
	done chan struct{}
	once sync.Once
	n    int
}

// NewPool prepares n workers (n < 1 means 1). The first call compiles the wasm.
func NewPool(n int) (*Pool, error) {
	if err := initEngine(); err != nil {
		return nil, err
	}
	n = max(n, 1)
	p := &Pool{idle: make(chan *instance, n), done: make(chan struct{}), n: n}
	for range n {
		p.idle <- nil
	}
	return p, nil
}

var ErrClosed = errors.New("parse: pool closed")

// Parse parses src with lang. The returned Tree references src without copying.
// ctx is checked while waiting for a worker; a running parse is not interrupted
// (WithCloseOnContextDone costs a goroutine wake-up per wasm call, measured 3.4x slower).
// A worker whose call fails is discarded and recreated.
func (p *Pool) Parse(ctx context.Context, lang Lang, src []byte) (*Tree, error) {
	if lang != TS && lang != TSX {
		return nil, fmt.Errorf("parse: unknown lang %d", lang)
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	var in *instance
	select {
	case <-p.done:
		return nil, ErrClosed
	case <-ctx.Done():
		return nil, ctx.Err()
	case in = <-p.idle:
	}
	if in == nil {
		var err error
		if in, err = newInstance(ctx); err != nil {
			p.idle <- nil
			return nil, err
		}
	}
	raw, err := in.run(ctx, lang, src)
	if err != nil {
		err = errors.Join(err, in.close())
		p.idle <- nil
		return nil, err
	}
	nodes, err := decode(raw, &engineTabs[lang])
	p.idle <- in
	if err != nil {
		return nil, err
	}
	return newTree(src, nodes), nil
}

// Release closes the idle workers; a later Parse makes a new one. A worker's
// memory grows to the largest file it parsed and never shrinks, so a job
// releases them when its parsing is done instead of holding them for the
// rest of its run and after it. Running parses are not waited for.
func (p *Pool) Release() error {
	var err error
	for range p.n {
		select {
		case in := <-p.idle:
			if in != nil {
				err = errors.Join(err, in.close())
			}
			p.idle <- nil
		default:
			return err
		}
	}
	return err
}

// Close waits for running parses, then releases every worker. Later Parse calls return ErrClosed.
func (p *Pool) Close() error {
	var err error
	p.once.Do(func() {
		close(p.done)
		for range p.n {
			if in := <-p.idle; in != nil {
				err = errors.Join(err, in.close())
			}
		}
	})
	return err
}
