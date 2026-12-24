#!/usr/bin/env bash
set -euo pipefail
cd "$(dirname "$0")/.."
export GOWORK=off GOTOOLCHAIN=local GORACE=atexit_sleep_ms=0
go version
go test -race -mod=readonly -count=1 -v -run '^TestM20' \
  ./src/di ./src/internal/compiler ./src/weaving ./src/provider ./src/contextx ./src/invocation ./src/kernel
