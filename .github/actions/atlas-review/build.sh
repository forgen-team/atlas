#!/usr/bin/env bash
# Builds atlas from this action's source into $RUNNER_TEMP/atlas-bin (no web UI: review-pr
# does not need it). Used when there is no release binary to download.
set -euo pipefail
bin="${RUNNER_TEMP:?}/atlas-bin"
mkdir -p "$bin"
src="$(cd "${ACTION_PATH:?}/../../.." && pwd)"
(cd "$src" && CGO_ENABLED=0 go build -trimpath -ldflags "-s -w -X main.version=$(git -C "$src" describe --tags --always 2>/dev/null || echo action)" -o "$bin/atlas" ./cmd/atlas)
echo "$bin" >> "${GITHUB_PATH:-/dev/null}"
"$bin/atlas" --version 2>/dev/null || true
