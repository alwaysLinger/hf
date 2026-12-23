#!/usr/bin/env bash
# Re-run in an independent temporary copy, keeping the signed-off measurements intact.
set -euo pipefail
cd "$(dirname "$0")/.."
base="$PWD"
new="$(mktemp -d)"
printf 'Fresh working copy and outputs at %s\n' "$new"
cp -R acceptance cmd lead php queue tools go.mod go.sum "$new/"
cd "$new"
mkdir -p bin results
export GOFLAGS=-buildvcs=false CGO_ENABLED=1
go version
go mod download
go mod verify
go build -o bin/hfgen ./cmd/hfgen
go build -o bin/server ./cmd/server
go build -o bin/load ./cmd/load
bin/hfgen -dir ./lead -exclude manual.go -strict -check
go vet ./...
go test -count=1 ./...
go test -race -count=1 ./lead ./acceptance ./cmd/hfgen
python3 tools/strict.py
python3 tools/dx.py >results/dx.log
if [[ "${1:-}" == "go" ]]; then
  python3 tools/contracts.py --modes manual,generated
  exit 0
fi
if [[ -z "${HYPERF_PHP_HOME:-}" ]]; then
  export HYPERF_PHP_HOME="$new/php-runtime"
  bash php/setup.sh
fi
bash php/probe.sh >results/php-behavior.json
python3 php/smoke.py >results/php-smoke.json
"$HYPERF_PHP_HOME/bin/php" -d swoole.use_shortname=Off tools/trace.php >results/trace-php.json
python3 tools/contracts.py
python3 tools/compat.py --out results
python3 tools/poll.py
if command -v "${REDIS_SERVER:-redis-server}" >/dev/null; then
  bash queue/probe.sh | tee results/redis-probe.log
else
  echo "Redis executable unavailable. Skipped queue probe." >&2
fi
if [[ "${1:-}" == "bench" ]]; then
  python3 tools/bench.py --out results/bench
  python3 tools/extended.py --out results/extended
  python3 tools/summary.py --out results
fi
printf 'Results in %s/results\n' "$new"
