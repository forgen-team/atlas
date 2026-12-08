#!/usr/bin/env bash
# Builds the demo workspace step by step, up to the code map and policy candidates.
# (`atlas init "$DEMO_DIR/repos"` does the same in one command; this script times each step.)
#   ATLAS    atlas binary (default: atlas on PATH)
#   DEMO_DIR the folder fetch.sh used (default ${TMPDIR:-/tmp}/atlas-demo) — data goes to $DEMO_DIR/data
#   DEMO_WS  workspace name (default demo)
# Your real data folder (~/Library/Application Support/Atlas) is never used: every command gets --data-dir.
# No LLM calls — run narrate.sh separately (it needs egress consent).
set -euo pipefail
ATLAS="${ATLAS:-atlas}"
DEMO_DIR="${DEMO_DIR:-${TMPDIR:-/tmp}/atlas-demo}"
DEMO_WS="${DEMO_WS:-demo}"
DATA="$DEMO_DIR/data"
LOGS="$DEMO_DIR/logs"
mkdir -p "$DATA" "$LOGS"

at() { "$ATLAS" --data-dir "$DATA" "$@" 2> >(grep -v 'applied migration' >&2); }
now() { perl -MTime::HiRes=time -e 'printf "%.3f", time'; }
step() { # step <name> <command…> : output in logs/<name>.txt, time in logs/times.tsv
  local name="$1"; shift
  local t0; t0=$(now)
  at "$@" | tee "$LOGS/$name.txt"
  printf '%s\t%.2f\n' "$name" "$(echo "$(now) - $t0" | bc)" >> "$LOGS/times.tsv"
}

: > "$LOGS/times.tsv"
at ws list | awk 'NR>1{print $2}' | grep -qx "$DEMO_WS" || at ws create "$DEMO_WS"
at source add-git "$DEMO_WS" "$DEMO_DIR"/repos/*
step sync    sync "$DEMO_WS"
step extract extract "$DEMO_WS"
step graph   graph "$DEMO_WS"
step policy  policy "$DEMO_WS" --top 10
echo "--- time (s)"; cat "$LOGS/times.tsv"
