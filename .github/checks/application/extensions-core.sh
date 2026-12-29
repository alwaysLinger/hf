#!/usr/bin/env bash
set -euo pipefail
cd "$(dirname "$0")/../../.."
export GOWORK=off GOTOOLCHAIN=local GORACE=atexit_sleep_ms=0
unset HF_HTTP_ADDR HF_HTTP_MAX_JSON_BYTES HF_SHUTDOWN_GRACE HF_ORDER_DIR HF_JOB_DIR
go version
go test -race -count=1 -v -mod=readonly ./di ./kernel ./aspect ./weaving ./cmd/hf -run '^TestM15'
go run -mod=readonly ./cmd/hf explain 'POST /orders' .
