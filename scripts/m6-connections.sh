#!/usr/bin/env bash
# Use a disposable Redis endpoint. Without one, start a private loopback instance.
set -euo pipefail
cd "$(dirname "$0")/.."
: "${HYPERF_PHP_HOME:?set to the runtime built by src/archive/m2/verify/php-runtime/setup.sh}"
[[ -x "$HYPERF_PHP_HOME/bin/php" && -f "$HYPERF_PHP_HOME/root/vendor/autoload.php" ]]
tmp=$(mktemp -d)
pid=
cleanup() {
    if [[ -n $pid ]]; then
        kill "$pid" 2>/dev/null || true
        wait "$pid" || true
    fi
    rm -rf -- "$tmp"
}
trap cleanup EXIT
if [[ -z ${M6_CONNECTION_REDIS:-} ]]; then
    port=$(python3 -c 'import socket; s=socket.socket(); s.bind(("127.0.0.1",0));print(s.getsockname()[1])')
    export M6_CONNECTION_REDIS="127.0.0.1:$port"
    redis-server --dir "$tmp" --bind 127.0.0.1 --port "$port" --save "" --appendonly no >"$tmp/redis.log" &
    pid=$!
    for _ in {1..100}; do
        grep -q "Ready to accept connections" "$tmp/redis.log" && break
        sleep 0.05
    done
    grep -q "Ready to accept connections" "$tmp/redis.log" || { cat "$tmp/redis.log" >&2; exit 1; }
fi
cp src/socketio/testdata/package{,-lock}.json "$tmp/"
npm ci --prefix "$tmp" --no-fund --no-audit --ignore-scripts --silent
export NODE_PATH="$tmp/node_modules" M6_CONNECTION_NODE=1 M6_CONNECTION_PHP=1
export GOWORK=off GOTOOLCHAIN=local GORACE=atexit_sleep_ms=0
go version
go test -v -race -count=1 ./src/websocket ./src/socketio
