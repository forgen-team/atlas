#!/usr/bin/env bash
# Measures impact recall on the demo repositories against their real merged pull requests.
#   GITHUB_TOKEN=<read-only token> ./recall.sh
# Clones the repositories with full history at the pinned commits (repos/<name> under
# RECALL_DIR), builds the workspace, pulls pull requests and issues from GitHub (read-only,
# about 1,500 requests, 5–7 minutes) and runs `atlas audit`. No LLM. Nothing from the cloned
# repositories is run. The token is read from the environment only.
set -euo pipefail
here="$(cd "$(dirname "$0")" && pwd)"
ATLAS="${ATLAS:-atlas}"
RECALL_DIR="${RECALL_DIR:-${TMPDIR:-/tmp}/atlas-recall}"
: "${GITHUB_TOKEN:?set GITHUB_TOKEN to a token that can read public repositories}"
mkdir -p "$RECALL_DIR/repos" "$RECALL_DIR/logs"

repos=()
while IFS=$'\t' read -r name url sha _license _what; do
  dir="$RECALL_DIR/repos/$name"
  if [ "$(git -C "$dir" rev-parse HEAD 2>/dev/null || true)" != "$sha" ]; then
    rm -rf "$dir"
    git clone -q --no-tags "$url" "$dir"
    git -C "$dir" -c advice.detachedHead=false checkout -q -B demo "$sha"
  fi
  repos+=("\"${url#https://github.com/}\"")
  echo "cloned: $name @ ${sha:0:12} ($(git -C "$dir" rev-list --count HEAD) commits)"
done < <(grep -v '^#' "$here/repos.tsv")

at() { "$ATLAS" --data-dir "$RECALL_DIR/data" "$@" 2> >(grep -v 'applied migration' >&2); }
if ! at ws list | awk 'NR>1{print $2}' | grep -qx demo; then
  at init "$RECALL_DIR/repos" --name demo --no-open > "$RECALL_DIR/logs/init.txt"
  at source add demo github --name gh-demo --token-env GITHUB_TOKEN \
    --config "{\"repos\":[$(IFS=,; echo "${repos[*]}")],\"since\":\"2015-01-01\"}"
fi
at pull demo gh-demo | tee "$RECALL_DIR/logs/pull.txt"
at audit demo | tee "$RECALL_DIR/logs/audit.txt" | grep '^■ Impact recall'
