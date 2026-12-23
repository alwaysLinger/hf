#!/usr/bin/env bash
set -euo pipefail
export GOWORK=off GOTOOLCHAIN=local GOPROXY=off PYTHONDONTWRITEBYTECODE=1
export GOMAXPROCS="${GOMAXPROCS:-4}"
export GOFLAGS="-buildvcs=false -p=2"
out="${1:?usage: bash run.sh FRESH_OUTPUT_DIRECTORY [--offline] [--mutate]}"
shift
mkdir -- "$out"
out="$(cd -- "$out" && pwd)"
cd "$(dirname "$0")"
go version | tee "$out/go-version.txt"
go vet ./... 2>&1 | tee "$out/vet.log"
go test -race -count=3 ./... 2>&1 | tee "$out/test-race.log"
python3 verify/compare.py "$out/report" "$@" 2>&1 | tee "$out/compare.log"
echo "Verified. See $out/report/summary.json and $out/report/boundaries.json."
