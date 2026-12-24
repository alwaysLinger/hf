#!/usr/bin/env bash
set -euo pipefail
cd "$(dirname "$0")/.."
export GOWORK=off GOTOOLCHAIN=local GORACE=atexit_sleep_ms=0
unset HF_ENV HF_CONFIG_DIR HF_HTTP_ADDR HF_HTTP_MAX_JSON_BYTES HF_SHUTDOWN_GRACE HF_JOB_DIR
for name in ${!HF_CFG__@}; do unset "$name"; done
go version
go test -mod=readonly -race -count=1 -v ./src/config ./src/di ./src/invocation ./src/queue/reliable ./src/internal/apicheck ./src/cmd/hf -run '^TestM17'
