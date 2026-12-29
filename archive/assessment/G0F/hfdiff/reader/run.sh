#!/usr/bin/env bash
set -euo pipefail
cd "$(dirname "$0")/.."
export GOWORK=off GOTOOLCHAIN=local GOPROXY=off
bin=$(mktemp ./reader/hfdiff.XXXXXXXX)
trap 'rm -f -- "$bin"' EXIT
go version
go test ./...
go build -buildvcs=false -trimpath -o "$bin" .
"$bin" version

check() {
  local expected=$1 fragment=$2 result rc=0
  shift 2
  printf 'hfdiff %s\n' "$*"
  result=$("$bin" "$@") || rc=$?
  printf '%s\nexit=%s\n' "$result" "$rc"
  if [[ $rc != "$expected" || $result != *"$fragment"* ]]; then
    printf 'Expected exit %s, containing %s\n' "$expected" "$fragment" >&2
    exit 1
  fi
}

check 0 '"outcome":"pass"' http examples/php.json examples/go-kit.json
check 1 '"pointer":"/content_type"' http --paths examples/php.json examples/go-old.json
check 1 '"code":"response_body"' http reader/order-php.json reader/order-go.json
check 1 '"pointer":"/raw/order/items/0/price"' http --paths reader/order-php.json reader/order-go.json
check 0 '"outcome":"pass"' rows --key order_id reader/orders.json reader/reversed.json
check 2 '"code":"duplicate_key"' rows --key order_id reader/orders.json reader/duplicate.json
