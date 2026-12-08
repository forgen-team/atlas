#!/usr/bin/env bash
# (Optional) Makes a few narrations and journey explanations for the demo workspace with this machine's AI provider.
# It sends public repository code only — do not point it at a data folder that holds company code.
#   ATLAS, DEMO_DIR, DEMO_WS : as in run.sh
#   DEMO_PROVIDER  claudecli (default, local claude CLI login) | anthropic | gateway
#   DEMO_LIMIT     at most this many targets per point (default 6)
#   DEMO_PORT      port of the temporary server used for the settings and journey APIs (default 47391, stopped at the end)
set -euo pipefail
ATLAS="${ATLAS:-atlas}"
DEMO_DIR="${DEMO_DIR:-${TMPDIR:-/tmp}/atlas-demo}"
DEMO_WS="${DEMO_WS:-demo}"
DEMO_PROVIDER="${DEMO_PROVIDER:-claudecli}"
DEMO_LIMIT="${DEMO_LIMIT:-6}"
DEMO_PORT="${DEMO_PORT:-47391}"
DATA="$DEMO_DIR/data"
at() { "$ATLAS" --data-dir "$DATA" "$@" 2> >(grep -v 'applied migration' >&2); }

"$ATLAS" --data-dir "$DATA" --port "$DEMO_PORT" --no-browser >"$DEMO_DIR/server.log" 2>&1 &
server=$!
trap 'kill $server 2>/dev/null || true' EXIT
base="http://127.0.0.1:$DEMO_PORT/v1"
for _ in $(seq 50); do curl -sf "$base/workspaces" >/dev/null && break; sleep 0.2; done
ws=$(curl -sf "$base/workspaces" | python3 -I -c 'import json,sys
d=json.load(sys.stdin); d=d.get("workspaces", d) if isinstance(d, dict) else d
print(next(w["id"] for w in d if w["name"]==sys.argv[1]))' "$DEMO_WS")

curl -sf -X PUT -H 'Content-Type: application/json' -d "{\"provider\":\"$DEMO_PROVIDER\"}" "$base/workspaces/$ws/settings/llm" >/dev/null
echo y | at llm consent "$DEMO_WS" --by demo | tail -1
at narrate "$DEMO_WS" --points L2,L4 --limit "$DEMO_LIMIT" --preview
at narrate "$DEMO_WS" --points L2,L4 --limit "$DEMO_LIMIT"

# Journeys: list them and explain the first DEMO_LIMIT.
curl -sf "$base/workspaces/$ws/flow/journeys" | python3 -I -c 'import json,sys
for j in json.load(sys.stdin)["journeys"][:int(sys.argv[1])]: print(j["id"])' "$DEMO_LIMIT" |
while read -r id; do
  curl -sf -X POST "$base/workspaces/$ws/flow/journeys/$id/narrate" | python3 -I -c 'import json,sys
d=json.load(sys.stdin); print("journey:", d["journey"]["name"], "· steps", d["journey"]["stepCount"])'
done
echo "--- egress log"; at egress "$DEMO_WS"
