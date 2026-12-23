#!/usr/bin/env bash
# Continuous checks use local tests and recorded observations. Live runs are separate.
set -euo pipefail
cd "$(dirname "$0")/.."
export GOWORK=off GOTOOLCHAIN=local GORACE=atexit_sleep_ms=0 PYTHONDONTWRITEBYTECODE=1
unset M4_LIVE M3_LIVE M3_DSN M3_POOL_TEST_DSN M3_REDIS_POOL_TEST M3_INJECT
case "${1:-all}" in
  all|core|adapters|records) suite=${1:-all} ;;
  *) echo "usage: bash scripts/check.sh [all|core|adapters|records]" >&2; exit 2;;
esac
if [[ $suite == all || $suite == core ]];then
  go version
  go vet ./...
  go test -race -count=1 ./...
  go run ./cmd/hf check .
  tmp=$(mktemp -d)
  trap 'rm -rf -- "$tmp"' EXIT
  go build -o "$tmp/hf" ./cmd/hf
  "$tmp/hf" new "$tmp/demo" example.org/demo
  (cd "$tmp/demo" && go test -race ./...)
fi
if [[ $suite == all || $suite == adapters ]];then
  for mod in m4/*/go.mod;do
    (cd "$(dirname "$mod")"
     echo "Checking $PWD"
     go vet -mod=readonly ./...
     go test -mod=readonly -race -count=1 ./...
     go mod verify)
  done
fi
if [[ $suite == all || $suite == records ]];then
  (cd history/M1 && sha256sum -c --quiet SHA256SUMS)
  (cd m3/baseline && sha256sum -c --quiet SHA256SUMS)
  (cd m3 && sha256sum -c --quiet SHA256SUMS && python3 verify/recorded.py)
  python3 m4/verify/recorded.py
  for script in scripts/*.sh m4/run.sh m4/*/*.sh;do bash -n "$script";done
fi
