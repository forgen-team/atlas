#!/usr/bin/env bash
# Clones the demo's public repositories at pinned commits, with their history up to that commit
# (about 12 MB in all): a depth-1 clone would make the history metrics (hotfixes, owners, co-change) meaningless.
# Nothing from the cloned repositories is run (no npm install, postinstall or build) — atlas only reads files.
#   Clones into repos/<name> under DEMO_DIR (default ${TMPDIR:-/tmp}/atlas-demo).
set -euo pipefail
here="$(cd "$(dirname "$0")" && pwd)"
DEMO_DIR="${DEMO_DIR:-${TMPDIR:-/tmp}/atlas-demo}"
mkdir -p "$DEMO_DIR/repos"
grep -v '^#' "$here/repos.tsv" | while IFS=$'\t' read -r name url sha _license _what; do
  dir="$DEMO_DIR/repos/$name"
  if [ "$(git -C "$dir" rev-parse HEAD 2>/dev/null || true)" = "$sha" ] &&
     [ "$(git -C "$dir" rev-parse --is-shallow-repository 2>/dev/null || true)" = "false" ]; then
    echo "unchanged: $name @ ${sha:0:12}"
    continue
  fi
  rm -rf "$dir"
  git init -q -b demo "$dir"
  git -C "$dir" remote add origin "$url"
  git -C "$dir" -c protocol.version=2 fetch -q --no-tags origin "$sha"
  git -C "$dir" -c advice.detachedHead=false checkout -q -B demo FETCH_HEAD
  printf 'fetched: %-20s @ %s  %s\n' "$name" "${sha:0:12}" "$(du -sh "$dir" | cut -f1)"
done
