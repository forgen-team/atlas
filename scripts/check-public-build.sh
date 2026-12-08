#!/bin/sh
# The public build (no tags) must carry no Witems link, Witems app mode or
# punisher export: none of their packages and none of their routes. Builds a
# throwaway binary (frontend not needed) and looks at its strings.
# It also looks for the claude-gateway (Witems) LLM provider's name: the public
# provider list and "what leaves this machine" table must not show it (QA-05),
# and the frontend, when built into the binary (make build), counts too.
# What is left on purpose (migrations' SQL comments, config's ATLAS_MODE env)
# is not matched here.
set -eu
cd "$(dirname "$0")/.."
tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT
CGO_ENABLED=0 go build -trimpath -o "$tmp/atlas" ./cmd/atlas
found=0
for s in \
	forgen-team/atlas/internal/witems \
	forgen-team/atlas/internal/fullsync \
	forgen-team/atlas/internal/publish \
	forgen-team/atlas/internal/export \
	/witems-link /publish/full /collect/paused /collector-token /export/punisher punisherUrl \
	collector.json export-cards claude-gateway; do
	if strings "$tmp/atlas" | grep -F -q -- "$s"; then
		echo "public build carries: $s" >&2
		found=1
	fi
done
[ "$found" = 0 ] && echo "public build: no Witems·punisher packages or routes"
exit "$found"
