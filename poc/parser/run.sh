#!/bin/sh
# Usage: ./run.sh <backend> <workers> <tag> [repo...]
# Writes out/<tag>.json (summary), out/<tag>.tsv (per file), out/<tag>.err (log + /usr/bin/time -l).
set -eu
cd "$(dirname "$0")"
backend=$1 workers=$2 tag=$3
shift 3
[ $# -gt 0 ] || set -- $HOME/src/erp/internal-erp-frontend $HOME/src/erp/internal-erp-backend
bin=bin/poc-cgo
[ "$backend" = cgo ] || bin=bin/poc-pure
mkdir -p out
/usr/bin/time -l "$bin" -backend "$backend" -workers "$workers" -out "out/$tag.tsv" "$@" >"out/$tag.json" 2>"out/$tag.err"
rss=$(awk '/maximum resident set size/ {printf "%.0f", $1/1048576}' "out/$tag.err")
wall=$(awk '/ real / {print $1}' "out/$tag.err")
python3 -c "import json,sys;d=json.load(open('out/$tag.json'));print('$tag', 'files',d['files'],'MB',round(d['mb'],1),'init_ms',d['init_ms'],'parse_ms',d['parse_ms'],'nodes',d['nodes'],'err',d['error_nodes']+d['missing_nodes'],'err_files',d['files_with_errors'],'failed',d['failed'],'symbols',d['symbols'],'peakRSS_MB',$rss,'wall_s',$wall)"
