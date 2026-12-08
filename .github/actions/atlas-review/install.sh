#!/usr/bin/env bash
# Puts the atlas release binary in $RUNNER_TEMP/atlas-bin and says so (installed=true).
# The tag: ATLAS_VERSION; else the action's own ref when it is a release tag (v1.2.3),
# or the newest release of a major tag (v1 → v1.x.y). With no tag, no such release or a
# failed download, it prints installed=false and the next steps build from source.
# Assets follow .goreleaser.yaml: atlas-<tag>-linux-<arch>.tar.gz and checksums.txt.
set -euo pipefail
repo="${ACTION_REPO:-forgen-team/atlas}"
out="${GITHUB_OUTPUT:-/dev/null}"
fallback() {
  echo "::notice::atlas: $1 — building from source instead"
  echo "installed=false" >> "$out"
  exit 0
}
tag="${ATLAS_VERSION:-}"
ref="${ACTION_REF:-}"
if [ -z "$tag" ]; then
  if [[ "$ref" =~ ^v[0-9]+\.[0-9]+\.[0-9]+$ ]]; then
    tag="$ref"
  elif [[ "$ref" =~ ^v[0-9]+$ ]]; then
    tag="$(gh release list --repo "$repo" --limit 50 --json tagName,isDraft,isPrerelease \
      --jq '.[] | select((.isDraft or .isPrerelease) | not) | .tagName' 2>/dev/null | grep -E "^$ref\.[0-9]+\.[0-9]+\$" | head -n1)" || tag=""
    [ -n "$tag" ] || fallback "no $ref.x release of $repo"
  else
    fallback "the action is used at '${ref:-?}', not a release tag"
  fi
fi
case "$(uname -m)" in x86_64) arch=amd64 ;; aarch64 | arm64) arch=arm64 ;; *) fallback "no release binary for CPU $(uname -m)" ;; esac
asset="atlas-$tag-linux-$arch.tar.gz"
bin="${RUNNER_TEMP:?}/atlas-bin"
dl="$RUNNER_TEMP/atlas-dl"
mkdir -p "$bin" "$dl"
gh release download "$tag" --repo "$repo" --pattern "$asset" --pattern checksums.txt --dir "$dl" --clobber ||
  fallback "could not download $asset from $repo"
(cd "$dl" && grep " $asset\$" checksums.txt | sha256sum -c -) || { echo "::error::atlas: checksum mismatch for $asset" >&2; exit 1; }
tar -xzf "$dl/$asset" -C "$dl"
install -m 0755 "$(find "$dl" -type f -name atlas | head -n1)" "$bin/atlas"
echo "$bin" >> "${GITHUB_PATH:-/dev/null}"
echo "installed=true" >> "$out"
"$bin/atlas" --version 2>/dev/null || true
