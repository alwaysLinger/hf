#!/usr/bin/env bash
set -euo pipefail
umask 077
out=${1:?usage: bash run.sh NEW_OUTPUT [--tidb]}
mkdir "$out"
out=$(cd "$out" && pwd)
cd "$(dirname "$0")/.."
bin=$(mktemp -d)
trap 'rm -rf -- "$bin"' EXIT
export GORACE=atexit_sleep_ms=0 GOMAXPROCS=3 GOWORK=off GOTOOLCHAIN=local PYTHONDONTWRITEBYTECODE=1
export M3_DB_USER=m3 M3_DB_PASS=m3test M3_DB_NAME=m3test M3_REDIS_PORT=16379
unset M4_LIVE M3_LIVE M3_DSN M3_POOL_TEST_DSN M3_REDIS_POOL_TEST M3_INJECT
go version | tee "$out/go-version.txt"
go vet ./...
go test -race -count=2 ./... | tee "$out/unit.log"
go run ./cmd/hf check . | tee "$out/hf.log"
go build -race -o "$bin/" ./cmd/m4 ./cmd/extended ./cmd/shop ./cmd/bridge
M3_DB_PORT=13306 python3 labs/verify/orders.py "$bin" "$out/mysql"
if [[ ${2:-} == --tidb ]];then
    M3_DB_PORT=14000 python3 labs/verify/orders.py "$bin" "$out/tidb"
fi
M3_DB_PORT=13306 python3 labs/verify/compare.py "$bin" "$out/regression"
