#!/usr/bin/env bash
# Run on new, disposable loopback MySQL and Redis services only.
set -euo pipefail
cd "$(dirname "$0")/../src"
export GOTOOLCHAIN=local GOWORK=off M3_DB_PORT=13306
go run ./cmd/bridge init
M4_LIVE=1 M3_LIVE=1 go test -race -count=1 -v ./async ./data
bin=$(mktemp -d)
trap 'rm -rf -- "$bin"' EXIT
go build -race -o "$bin/shop" ./cmd/shop
python3 ../scripts/order-flow.py "$bin/shop"
