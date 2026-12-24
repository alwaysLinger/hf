#!/usr/bin/env bash
# Measure an isolated in-memory application over loopback, never a user service.
set -euo pipefail
cd "$(dirname "$0")/.."
export GOWORK=off GOTOOLCHAIN=local GOMAXPROCS=4 GORACE=atexit_sleep_ms=0
unset HF_HTTP_ADDR HF_HTTP_MAX_JSON_BYTES HF_SHUTDOWN_GRACE GOFLAGS
go version
echo "GOMAXPROCS=$GOMAXPROCS; concurrency=24; race=on; fresh listener per round"
M7_ACCEPTANCE=1 go test -mod=readonly -race -count=1 -timeout=120s -v ./src/internal/acceptance
echo "GOMAXPROCS=$GOMAXPROCS; race=off; benchmem; benchtime=200ms; count=3"
go test -mod=readonly -run='^$' -bench=. -benchmem -benchtime=200ms -count=3 -timeout=120s ./src/internal/acceptance | sed 's/[[:space:]]*$//'
