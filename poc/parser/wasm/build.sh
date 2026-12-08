#!/bin/sh
# Builds wasm/ts.wasm from the *same* C sources the CGO backend links:
# tree-sitter core (go-tree-sitter v0.25.0) + tree-sitter-typescript v0.23.2.
set -eu
cd "$(dirname "$0")"
M=$(go env GOMODCACHE)
CORE=$M/github.com/tree-sitter/go-tree-sitter@v0.25.0
TS=$M/github.com/tree-sitter/tree-sitter-typescript@v0.23.2
OPT=${OPT:--O2}
cc1() { zig cc --target=wasm32-wasi-musl $OPT -std=c11 -DHAVE_ENDIAN_H -D_DEFAULT_SOURCE -I "$CORE/include" -I "$CORE/src" "$@"; }
cc1 -c "$CORE/src/lib.c" -o core.o
cc1 -I "$TS/typescript/src" -c "$TS/typescript/src/parser.c" -o ts_parser.o
cc1 -I "$TS/typescript/src" -c "$TS/typescript/src/scanner.c" -o ts_scanner.o
cc1 -I "$TS/tsx/src" -c "$TS/tsx/src/parser.c" -o tsx_parser.o
cc1 -I "$TS/tsx/src" -c "$TS/tsx/src/scanner.c" -o tsx_scanner.o
cc1 -c helper.c -o helper.o
zig cc --target=wasm32-wasi-musl -mexec-model=reactor $OPT core.o ts_parser.o ts_scanner.o tsx_parser.o tsx_scanner.o helper.o \
  -Wl,--strip-debug -Wl,-z,stack-size=1048576 -o ts.wasm
rm -f *.o
ls -l ts.wasm
