#!/usr/bin/env bash
set -euo pipefail
export GOWORK=off GOTOOLCHAIN=local GOPROXY=off PYTHONDONTWRITEBYTECODE=1
export GOMAXPROCS="${GOMAXPROCS:-3}" GOFLAGS="-buildvcs=false -p=2"
out="${1:?usage: bash run.sh FRESH_OUTPUT_DIRECTORY [--offline]}"
shift
mkdir -- "$out"
out="$(cd -- "$out" && pwd)"
cd "$(dirname "$0")"
flags=()
httpflags=()
case "${1:-}" in
  --offline) flags=(--offline); httpflags=(--offline "$PWD/evidence/primary/http");;
  '') ;;
  *) echo "expected --offline or no flag" >&2; exit 2;;
esac
go version | tee "$out/go-version.txt"
go vet ./... 2>&1 | tee "$out/vet.log"
go test -race -count=3 ./... 2>&1 | tee "$out/test-race.log"
go run ./cmd/hf weave-check ./weaving/example
python3 verify/assembly.py "$out/assembly" "${flags[@]}"
python3 verify/extra.py "$out/extra" "${flags[@]}"
python3 requestlab/verify.py "$out/http" "${httpflags[@]}"
python3 application/verify.py "$out/host"
python3 verify/compare.py "$out/m1" --mutate "${flags[@]}"
printf 'Checks finished. Inspect %s and http/differences.json for known differences.\n' "$out"
