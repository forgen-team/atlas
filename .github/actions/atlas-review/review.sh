#!/usr/bin/env bash
# atlas init (no LLM) on the checked-out repository → review-pr base...head. The report path is the report output.
set -euo pipefail
: "${BASE_SHA:?runs on pull_request events only}" "${HEAD_SHA:?runs on pull_request events only}"
export ATLAS_LLM_PROVIDER=none ATLAS_LLM_CLAUDE_BIN=/usr/bin/false
atlas="${ATLAS_BIN:-atlas}"
data="${RUNNER_TEMP:?}/atlas-data"
repo="$(cd "${GITHUB_WORKSPACE:-.}/${REPO_PATH:-.}" && pwd)"
report="$RUNNER_TEMP/atlas-review.md"
if [ "$(git -C "$repo" rev-parse --is-shallow-repository)" = true ]; then
  echo "::warning::shallow checkout — give actions/checkout fetch-depth: 0 so the base commit and the history (people to ask) are there"
fi
args=(review-pr pr --base "$BASE_SHA" --head "$HEAD_SHA" --lang "${REVIEW_LANG:-en}" --max "${MAX_ITEMS:-10}")
[ "${CARD_TITLES:-true}" = true ] || args+=(--hide-card-titles)
mkdir -p "$data"
"$atlas" --data-dir "$data" init "$repo" --name pr --no-open >&2
"$atlas" --data-dir "$data" "${args[@]}" > "$report"
echo "report=$report" >> "${GITHUB_OUTPUT:-/dev/null}"
cat "$report" >> "${GITHUB_STEP_SUMMARY:-/dev/null}"
