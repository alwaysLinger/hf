#!/usr/bin/env bash
# Run after .github/checks/core/live.sh against the same fresh loopback database.
set -euo pipefail
cd "$(dirname "$0")/../../.."
export GOWORK=off GOTOOLCHAIN=local GORACE=atexit_sleep_ms=0 M3_DB_PORT=13306
: "${HYPERF_PHP_HOME:?use the isolated M3 runtime}"
unset M3_INJECT HF_AUDIT_JOBS
tmp=$(mktemp -d)
trap 'rm -rf -- "$tmp"' EXIT
archive=${M5_MULTIPLEX_ZIP:-"$tmp/mux.zip"}
if [[ -z "${M5_MULTIPLEX_ZIP:-}" ]]; then
    curl -fsSL --proto '=https' --max-time 120 --retry 2 \
      https://codeload.github.com/hyperf/multiplex/legacy.zip/1c6a0fd71f1ee3aa01a89e55c1fcd2312f11993f -o "$archive"
fi
echo "95aee6b47c8710aa1de8937ad9e2e5cbd594948f368d73838d508c1349ac5ea0  $archive" | sha256sum -c --quiet -
unzip -q "$archive" -d "$tmp"
export M5_MULTIPLEX_SRC="$tmp/hyperf-multiplex-1c6a0fd/src"
socket=${M5_MULTIPLEX_SOCKET_ZIP:-"$tmp/socket.zip"}
if [[ -z "${M5_MULTIPLEX_SOCKET_ZIP:-}" ]]; then
    curl -fsSL --proto '=https' --max-time 120 --retry 2 \
      https://codeload.github.com/hyperf/multiplex-socket/legacy.zip/81ff3fba705a991fd88dd60c2a89bcd1c80d2ebf -o "$socket"
fi
echo "648de9cfaa051956a594c2bc79b8779865fd55c3fd7a71fbc08d95c91f1629fb  $socket" | sha256sum -c --quiet -
unzip -q "$socket" -d "$tmp"
export M5_MULTIPLEX_SOCKET_SRC="$tmp/hyperf-multiplex-socket-81ff3fb/src"
go test -race -count=1 -timeout=30s -v -run '^TestHyperfMultiplexClient$' ./rpc
go build -race -o "$tmp/shop" ./cmd/shop
go test -race -run '^$' ./protocol
python3 .github/checks/services/registry-flow.py "$tmp/shop" --php
