#!/bin/sh
# Release config check: `goreleaser check` when goreleaser is installed, otherwise parse the config and check only the values that must hold.
set -eu
cd "$(dirname "$0")/.."
if command -v goreleaser >/dev/null 2>&1; then
	goreleaser check
else
	echo "goreleaser is not installed, so only the config is parsed (install it with brew for the full check)." >&2
	ruby -ryaml -e '
c = YAML.load_file(".goreleaser.yaml")
fail "version must be 2" unless c["version"] == 2
b = c.fetch("builds").first
fail "targets must be darwin and linux x amd64 and arm64" unless b["goos"].sort == %w[darwin linux] && b["goarch"].sort == %w[amd64 arm64]
fail "CGO_ENABLED=0 is required for cross builds" unless b["env"].include?("CGO_ENABLED=0")
fail "macOS must use a universal binary" unless c.fetch("universal_binaries").first["replace"] == true
fail "checksum algorithm must be sha256" unless c.fetch("checksum")["algorithm"] == "sha256"
fail "tap upload must stay off (until the first public release is decided)" unless c.fetch("homebrew_casks").first["skip_upload"] == true
fail "the release must be a draft" unless c.fetch("release")["draft"] == true
'
fi
ruby -c packaging/homebrew/Formula/atlas.rb >/dev/null
echo "release config OK"
