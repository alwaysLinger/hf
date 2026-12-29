#!/usr/bin/env bash
# Closed-loop, isolated application. All clients target a loopback listener
# allocated by the test itself. M18_SECONDS applies to each worker count.
set -euo pipefail
cd "$(dirname "$0")/../../.."
export GOWORK=off GOTOOLCHAIN=local GORACE=atexit_sleep_ms=0
unset HF_HTTP_ADDR HF_HTTP_MAX_JSON_BYTES HF_SHUTDOWN_GRACE
export M18_SOAK=1 M18_SECONDS="${M18_SECONDS:-4}" M18_WORKERS="${M18_WORKERS:-1,16,64}"
export M18_ROUNDS="${M18_ROUNDS:-1}" M18_RACE="${M18_RACE:-0}" GOMAXPROCS="${GOMAXPROCS:-4}"
case "$M18_RACE" in
  0) race=false ;;
  1) race=true ;;
  *) echo 'Use M18_RACE=0 or 1' >&2; exit 2 ;;
esac
go version
go test -mod=readonly -race="$race" -timeout=25h -count=1 -v -run '^TestM18Soak$' ./internal/acceptance
