#!/usr/bin/env bash
set -euo pipefail
cd "$(dirname "$0")"
if [ "$#" -lt 1 ]; then echo "Usage: bash reproduce.sh NEW_OUTPUT_DIR [prepare]" >&2; exit 2; fi
mkdir -m 700 "$1"
OUT=$(cd "$1" && pwd)
ROOT=$PWD
export GOWORK=off GOTOOLCHAIN=go1.26.12 GOMAXPROCS=1 GOMEMLIMIT=820MiB CGO_ENABLED=1 GOFLAGS="-p=1 -buildvcs=false -mod=readonly"
export PYTHONDONTWRITEBYTECODE=1
unset TEST_MYSQL_DSN TEST_POSTGRES_DSN
mkdir -p "$OUT/bin" "$OUT/raw" "$OUT/holdout" "$OUT/s1minimal"
sha256sum -c freeze.sha256
go version
A="$OUT/s1.tgz"
B="$OUT/s2.tgz"
if [ -n "${S1_ARCHIVE:-}" ]; then cp "$S1_ARCHIVE" "$A"; else curl -fsSL --retry 2 https://codeload.github.com/QuantumNous/new-api/tar.gz/refs/tags/v1.0.0-rc.53 -o "$A"; fi
if [ -n "${S2_ARCHIVE:-}" ]; then cp "$S2_ARCHIVE" "$B"; else curl -fsSL --retry 2 https://codeload.github.com/gotify/server/tar.gz/refs/tags/v3.2.0 -o "$B"; fi
python3 - "$A" "$B" "$OUT" <<'PY'
from run_s1 import expand
from holdout.replay import extract
from pathlib import Path
import sys
a,b,d=map(Path,sys.argv[1:])
expand(a,d)
extract(d,b)
PY
# Compile only. No server processes.
( cd tools/rg; go mod download github.com/quasilyte/go-ruleguard/dsl; go build -o "$OUT/bin/rg0" github.com/quasilyte/go-ruleguard/cmd/ruleguard )
( cd tools/tx; go build -o "$OUT/bin/txbypass" github.com/mpyw/txbypass/cmd/txbypass )
( cd "$OUT/new-api-1.0.0-rc.53"; go test -c -o "$OUT/bin/s1.test" ./model )
( cd "$OUT/server-3.2.0"; go test -c -o "$OUT/bin/s2.test" ./database )
if [ "${2:-}" = prepare ]; then echo 'Build prerequisites verified'; exit 0; fi
export GOPROXY=off
python3 static.py "$A" "$OUT/bin" "$OUT/raw/static-s1"
python3 run_s1.py "$A" "$OUT/raw/s1"
python3 baseline_s2.py "$B" "$OUT/bin" "$OUT/raw/static-s2"
python3 holdout/replay.py --archive "$B" --out "$OUT/holdout"
python3 holdout/watch.py --archive "$B" --out "$OUT/holdout"
python3 check_named.py "$A" "$B" "$OUT/bin" "$OUT/raw/named"
python3 s1minimal/replay.py "$OUT/new-api-1.0.0-rc.53" --out "$OUT/s1minimal/reference"
python3 summarize.py "$OUT"
cmp "$OUT/matrix.csv" matrix.csv
echo "Verdicts matched: $OUT/matrix.csv"
