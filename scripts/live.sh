#!/usr/bin/env bash
# Run on new, disposable loopback MySQL and Redis services only.
set -euo pipefail
cd "$(dirname "$0")/../src"
export GOTOOLCHAIN=local GOWORK=off M3_DB_PORT=13306
export GORACE=atexit_sleep_ms=0
unset HF_RPC_NODES HF_RPC_CONSUL HF_RPC_ETCD HF_RPC_NACOS HF_RPC_DEBUG HF_AUDIT_JOBS HF_AUDIT_FAIL HF_JOB_DRIVER HF_JOB_RULE HF_JOB_ENDPOINT M3_INJECT
go run ./cmd/bridge init
M4_LIVE=1 M3_LIVE=1 go test -race -count=1 -v ./async ./data
M4B_LIVE=1 go test -race -count=1 -v ./queue/outbox ./queue/redisstream ./memory ./schedule
bin=$(mktemp -d)
trap 'rm -rf -- "$bin"' EXIT
go build -race -o "$bin/shop" ./cmd/shop
python3 ../scripts/order-flow.py "$bin/shop"
python3 ../scripts/m4b-flow.py "$bin/shop"
python3 ../scripts/m5-flow.py "$bin/shop"
