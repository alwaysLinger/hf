#!/usr/bin/env bash
# Both SQLite and the race detector require cgo.
set -euo pipefail
root=$(cd -- "$(dirname -- "$0")/../../.." && pwd -P)
tmp=$(mktemp -d)
trap 'rm -rf -- "$tmp"' EXIT
export GOWORK=off GOTOOLCHAIN=local

go build -C "$root" -mod=readonly -o "$tmp/hf" ./cmd/hf
cp -R "$root/aop/testdata/clients" "$tmp/clients"
cd "$tmp/clients"
mv clients.mod go.mod
mv clients.sum go.sum
go mod edit -replace="github.com/hyperf/hf=$root"

run_clients() {
  local mode=$1 tool=$2 test
  "$tool" test -mod=readonly -race -count=1 -v . -args "-mode=$mode" | tee "$tmp/$mode.log"
  for test in TestRedis TestGORM TestGRPC; do
    grep -Fq -- "--- PASS: $test (" "$tmp/$mode.log" || {
      echo "$mode: missing or skipped $test" >&2
      exit 1
    }
  done
}

go mod verify
run_clients native go
run_clients woven "$tmp/hf"
go mod verify
