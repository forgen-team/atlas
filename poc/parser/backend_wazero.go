package main

import (
	"context"
	_ "embed"
	"encoding/binary"
	"fmt"
	"sync"

	"github.com/tetratelabs/wazero"
	"github.com/tetratelabs/wazero/api"
	"github.com/tetratelabs/wazero/imports/wasi_snapshot_preview1"
)

//go:embed wasm/ts.wasm
var tsWasm []byte

func init() { backends["wasm"] = newWasmWorker }

// One runtime + compiled module shared; one module instance (own memory) per worker.
var (
	wasmOnce     sync.Once
	wasmRuntime  wazero.Runtime
	wasmCompiled wazero.CompiledModule
	wasmErr      error
)

type wasmWorker struct {
	ctx                       context.Context
	mod                       api.Module
	alloc, free, parseFn, buf api.Function
	names                     [2][]string
}

func newWasmWorker() (worker, error) {
	ctx := context.Background()
	wasmOnce.Do(func() {
		wasmRuntime = wazero.NewRuntime(ctx)
		wasi_snapshot_preview1.MustInstantiate(ctx, wasmRuntime)
		wasmCompiled, wasmErr = wasmRuntime.CompileModule(ctx, tsWasm)
	})
	if wasmErr != nil {
		return nil, wasmErr
	}
	mod, err := wasmRuntime.InstantiateModule(ctx, wasmCompiled,
		wazero.NewModuleConfig().WithName("").WithStartFunctions("_initialize"))
	if err != nil {
		return nil, err
	}
	w := &wasmWorker{ctx: ctx, mod: mod,
		alloc: mod.ExportedFunction("atlas_alloc"), free: mod.ExportedFunction("atlas_free"),
		parseFn: mod.ExportedFunction("atlas_parse"), buf: mod.ExportedFunction("atlas_buf")}
	count, name := mod.ExportedFunction("atlas_symbol_count"), mod.ExportedFunction("atlas_symbol_name")
	for lang := range 2 {
		r, err := count.Call(ctx, uint64(lang))
		if err != nil {
			return nil, err
		}
		names := make([]string, r[0])
		for id := range names {
			p, err := name.Call(ctx, uint64(lang), uint64(id))
			if err != nil {
				return nil, err
			}
			names[id] = w.cString(uint32(p[0]))
		}
		w.names[lang] = names
	}
	return w, nil
}

func (w *wasmWorker) cString(ptr uint32) string {
	mem := w.mod.Memory()
	var b []byte
	for i := ptr; ; i++ {
		c, ok := mem.ReadByte(i)
		if !ok || c == 0 {
			return string(b)
		}
		b = append(b, c)
	}
}

func (w *wasmWorker) parse(lang int, src []byte) (Stats, error) {
	r, err := w.alloc.Call(w.ctx, uint64(len(src)+1))
	if err != nil || r[0] == 0 {
		return Stats{}, fmt.Errorf("alloc %d: %v", len(src), err)
	}
	ptr := r[0]
	defer func() {
		if _, err := w.free.Call(w.ctx, ptr); err != nil {
			panic(err) // a failed free means the instance is broken
		}
	}()
	if !w.mod.Memory().Write(uint32(ptr), src) {
		return Stats{}, fmt.Errorf("write out of range")
	}
	r, err = w.parseFn.Call(w.ctx, uint64(lang), ptr, uint64(len(src)))
	if err != nil {
		return Stats{}, err
	}
	n := uint32(r[0])
	if n == 0xFFFFFFFF {
		return Stats{}, fmt.Errorf("atlas_parse failed")
	}
	b, err := w.buf.Call(w.ctx)
	if err != nil {
		return Stats{}, err
	}
	raw, ok := w.mod.Memory().Read(uint32(b[0]), n*12) // view, no copy
	if !ok {
		return Stats{}, fmt.Errorf("read out of range")
	}
	names := w.names[lang]
	var st Stats
	for i := uint32(0); i < n; i++ {
		head := binary.LittleEndian.Uint32(raw[i*12:])
		sym := int(head & 0xFFFF)
		kind := "ERROR"
		if sym < len(names) {
			kind = names[sym]
		}
		st.visit(kind, head&(1<<16) != 0, head&(1<<17) != 0)
	}
	return st, nil
}

func (w *wasmWorker) close() {
	if err := w.mod.Close(w.ctx); err != nil {
		panic(err)
	}
}
