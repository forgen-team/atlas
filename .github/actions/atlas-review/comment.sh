#!/usr/bin/env bash
# Keeps one atlas comment on the PR: a comment starting with the marker (<!-- atlas-review-pr -->)
# is edited, else one is added. A read-only token (a PR from a fork) only warns — the result is
# already in the job summary.
set -euo pipefail
marker='<!-- atlas-review-pr -->'
: "${PR_NUMBER:?}" "${REPORT:?}" "${GITHUB_REPOSITORY:?}"
head -n1 "$REPORT" | grep -qxF "$marker" || { echo "the report does not start with the marker" >&2; exit 1; }
id="$(gh api --paginate "repos/$GITHUB_REPOSITORY/issues/$PR_NUMBER/comments" \
  --jq ".[] | select(.body | startswith(\"$marker\")) | .id" | tail -n1)" || id=""
if [ -n "$id" ] && gh api --method PATCH "repos/$GITHUB_REPOSITORY/issues/comments/$id" -F "body=@$REPORT" --silent; then
  echo "comment edited: $id"
elif gh api --method POST "repos/$GITHUB_REPOSITORY/issues/$PR_NUMBER/comments" -F "body=@$REPORT" --silent; then
  echo "comment added"
else
  echo "::warning::could not comment on the PR (a fork PR gets a read-only token) — the result is in the job summary"
fi
