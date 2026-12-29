#!/usr/bin/env bash
# Run only with the private Nacos launcher and PHP runtime wrapper.
set -euo pipefail
umask 077
cd "$(dirname "$0")/../../.."
root=$PWD
export GOWORK=off GOTOOLCHAIN=local GORACE=atexit_sleep_ms=0
export HF_PRICING_PHP="$root/rpc/testdata/nacos.php" HF_ORDERS_REDIS=127.0.0.1:16379
unset REDISCLI_AUTH
work=$(mktemp -d)
pid=
finish() {
    if [[ -n $pid ]]; then
        kill -TERM "$pid" 2>/dev/null || true
        wait "$pid" 2>/dev/null || true
    fi
    rm -rf -- "$work"
}
trap finish EXIT
trap 'exit 130' INT TERM

# governance-live uses port 16379. Never reuse an unrelated listener.
redis-server --version
redis-server --bind 127.0.0.1 --port 16379 --save '' --appendonly no --dir "$work" >"$work/redis.log" 2>&1 &
pid=$!
for _ in {1..100}; do
    kill -0 "$pid" 2>/dev/null || break
    if grep -q 'Ready to accept connections' "$work/redis.log"; then break; fi
    sleep .05
done
redis=(redis-cli -h 127.0.0.1 -p 16379 --raw)
if ! kill -0 "$pid" 2>/dev/null || ! "${redis[@]}" INFO server | tr -d '\r' | grep -Fx "process_id:$pid"; then
    tail -n 8 "$work/redis.log" >&2
    exit 1
fi

mkdir "$work/orders"
cp rpc/testdata/orders/*.go "$work/orders/"
(
    cd "$work/orders"
    go mod init example.org/orders
    module=github.com/hyperf/hf
    go mod edit -go=1.26.0 -require="$module@v0.0.0" -replace="$module=$root"
    go list -mod=mod -deps -test ./... >/dev/null
    go list -mod=readonly -m "$module" github.com/redis/go-redis/v9
    go vet -mod=readonly ./...
    go test -mod=readonly -race -count=1 -timeout=120s -v -run '^TestOrders$' ./... | tee "$work/log"
    if grep -Eq '^[[:space:]]*--- SKIP:' "$work/log" || [[ $(grep -c '^--- PASS: TestOrders ' "$work/log") != 1 ]]; then
        echo 'incomplete orders test' >&2
        exit 1
    fi
)
test "$("${redis[@]}" DBSIZE)" = 0
make governance-live
