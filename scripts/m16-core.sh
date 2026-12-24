#!/usr/bin/env bash
set -euo pipefail
cd "$(dirname "$0")/.."
export GOWORK=off GOTOOLCHAIN=local GORACE=atexit_sleep_ms=0
unset HF_ENV HF_CONFIG_DIR HF_HTTP_ADDR HF_HTTP_MAX_JSON_BYTES HF_SHUTDOWN_GRACE
for name in ${!HF_CFG__@}; do unset "$name"; done
go version
unset M16_CATALOG_LIVE M16_TASKS_LIVE
go test -mod=readonly -race -count=1 -v ./src ./src/config ./src/internal/compiler ./src/cmd/hf ./src/starter/... \
  -run '^TestM16(Profile|Compiler|Build|Starter|Catalog(Validation|Cache|SQL)|Tasks(Validation|Invalid|Rules))'
