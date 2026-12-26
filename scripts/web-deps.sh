#!/bin/sh
# Installs the web/ dependencies (npm ci) only when they are needed, and never empties node_modules for nothing.
# Why: `npm ci` deletes node_modules BEFORE it fetches. @forgen-team/* is private on GitHub Packages
# (web/.npmrc), so without NODE_AUTH_TOKEN the fetch fails after the folder is already gone — and when
# node_modules is a symlink shared with other worktrees, theirs is emptied too.
#   1. node_modules matches package-lock.json → skip (no token needed).
#   2. node_modules is a symlink that does not match → stop; never delete or install into it.
#   3. web/.npmrc points a scope at a private registry (internal build) and an install is needed but there
#      is no token (or the token cannot read the packages) → stop BEFORE deleting.
#   4. no web/.npmrc (the public edition: design packages vendored as web/vendor/*.tgz, lock file on the
#      public registry) → npm ci straight away, no token.
# Usage: scripts/web-deps.sh [make-target]   (the target is only used in the hint)
set -eu
cd "$(dirname "$0")/../web"
goal=${1:-build}

# package-lock.json vs the lockfile npm leaves in node_modules (.package-lock.json):
# every locked package is installed with the same version/integrity (optional ones may be missing, e.g. another OS's binaries) and nothing extra is installed.
up_to_date() {
	[ -f node_modules/.package-lock.json ] || return 1
	node -e '
const fs = require("fs");
const want = JSON.parse(fs.readFileSync("package-lock.json", "utf8")).packages || {};
const have = JSON.parse(fs.readFileSync("node_modules/.package-lock.json", "utf8")).packages || {};
for (const [k, w] of Object.entries(want)) {
	if (k === "" || w.link) continue;
	const h = have[k];
	if (!h) { if (w.optional) continue; process.exit(1); }
	if (h.version !== w.version || (w.integrity && h.integrity && h.integrity !== w.integrity)) process.exit(1);
}
for (const k of Object.keys(have)) if (!want[k]) process.exit(1);
' 2>/dev/null
}

if up_to_date; then
	echo "web: node_modules matches package-lock.json — skipping npm ci"
	exit 0
fi

# Does the install need the private registry? Only when web/.npmrc names one (the public edition has none).
private=0
[ -f .npmrc ] && private=1
if [ "$private" = 1 ]; then
	hint="NODE_AUTH_TOKEN=\$(gh auth token) make $goal"
else
	hint="make $goal"
fi

if [ -L node_modules ]; then
	echo "web: node_modules is a symlink ($(readlink node_modules)) and does not match package-lock.json." >&2
	echo "web: not touching it (npm ci would empty the shared folder). Replace it with a real folder for this worktree, then run:" >&2
	echo "web:   $hint" >&2
	exit 1
fi

if [ "$private" = 0 ]; then
	npm ci --no-audit --no-fund --loglevel=error --update-notifier=false
	exit 0
fi

if [ -z "${NODE_AUTH_TOKEN:-}" ]; then
	echo "web: dependencies must be installed, but NODE_AUTH_TOKEN is not set (@forgen-team/* is private on GitHub Packages)." >&2
	echo "web: stopped before npm ci so node_modules is left as it is." >&2
	echo "web: run it again with a token: $hint" >&2
	exit 1
fi

# A token that is set but expired or without read:packages fails the same way (after the wipe), so ask the registry first.
if ! npm view @forgen-team/tokens version >/dev/null 2>&1; then
	echo "web: NODE_AUTH_TOKEN cannot read @forgen-team/* (expired, no read:packages, or no network)." >&2
	echo "web: stopped before npm ci so node_modules is left as it is. Try: $hint" >&2
	exit 1
fi

npm ci --no-audit --no-fund --loglevel=error --update-notifier=false
