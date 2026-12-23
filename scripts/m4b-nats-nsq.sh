#!/usr/bin/env bash
# Fresh loopback instances on OS-assigned ports. No running service is touched.
set -euo pipefail
umask 077
cd "$(dirname "$0")/.."
export GOWORK=off GOTOOLCHAIN=local
[[ "$(uname -sm)" == "Linux x86_64" ]]
tmp=$(mktemp -d)
pids=()
cleanup() {
    for pid in "${pids[@]}"; do kill "$pid" 2>/dev/null || true; done
    for pid in "${pids[@]}"; do wait "$pid" || true; done
    rm -rf -- "$tmp"
}
trap cleanup EXIT
trap 'exit 130' INT TERM

broker() {
    set -e  # Keep hash checks fatal inside command substitutions.
    local name=$1 url=$2 path=$3 tarhash=$4 binhash=$5
    local exe="${M4_BROKER_BIN:-$tmp}/$name"
    if [[ ! -x "$exe" ]]; then
        exe="$tmp/$name"
        curl -fsSL --retry 2 --max-time 180 --proto '=https' "$url" -o "$tmp/$name.tar.gz"
        echo "$tarhash  $tmp/$name.tar.gz" | sha256sum -c --quiet -
        tar xzf "$tmp/$name.tar.gz" -O "$path" >"$exe"
        chmod 700 "$exe"
    fi
    echo "$binhash  $exe" | sha256sum -c --quiet -
    printf '%s\n' "$exe"
}

nats=$(broker nats-server \
    https://github.com/nats-io/nats-server/releases/download/v2.11.8/nats-server-v2.11.8-linux-amd64.tar.gz \
    nats-server-v2.11.8-linux-amd64/nats-server \
    397a6deffb5533e160de0cca322bc3dcaec7fb7282d66a3dfa87a9c183152ad1 \
    07828a3ed0e251465ac06f756ec6e81d3f0813bf93c79e6c1c58387d5355f5c4)
nsqd=$(broker nsqd \
    https://s3.amazonaws.com/bitly-downloads/nsq/nsq-1.3.0.linux-amd64.go1.21.5.tar.gz \
    nsq-1.3.0.linux-amd64.go1.21.5/bin/nsqd \
    eeeb62e003ca7c514b6cb6ef1bbe9d3754f14657ef276e3ebb54b5d57bd7988a \
    8f58d2e916e97c86933bf7465a8ed55cf619bd2020e5a8454220158e2e393154)
mkdir "$tmp/q"
"$nats" -a 127.0.0.1 -p -1 -js -sd "$tmp/store" >"$tmp/nats.log" 2>&1 &
pids+=("$!")
"$nsqd" --tcp-address=127.0.0.1:0 --http-address=127.0.0.1:0 --broadcast-address=127.0.0.1 \
    --node-id=27 --mem-queue-size=0 --sync-every=1 --msg-timeout=10s --data-path="$tmp/q" >"$tmp/nsq.log" 2>&1 &
pids+=("$!")
for i in {1..150}; do
    if grep -q 'Server is ready' "$tmp/nats.log" && grep -q 'TCP: listening' "$tmp/nsq.log" && grep -q 'HTTP: listening' "$tmp/nsq.log"; then break; fi
    sleep .05
done
addr() {
    grep -F "$1" "$2" | grep -Eo '127\.0\.0\.1:[0-9]+'
}
M4B_TEST_NATS="nats://$(addr 'Listening for client connections' "$tmp/nats.log")"
M4B_TEST_NSQ=$(addr 'TCP: listening' "$tmp/nsq.log")
M4B_TEST_NSQ_HTTP=$(addr 'HTTP: listening' "$tmp/nsq.log")
export M4B_TEST_NATS M4B_TEST_NSQ M4B_TEST_NSQ_HTTP
kill -0 "${pids[@]}"
go version
echo 'nats-server 2.11.8 + nsqd 1.3.0'
go vet -mod=readonly ./src/queue/{nats,nsq}
if ! go test -mod=readonly -race -count=1 -timeout=45s -v ./src/queue/{nats,nsq} >"$tmp/test.log" 2>&1; then
    cat "$tmp/test.log" >&2
    exit 1
fi
grep -E 'live (nsqd|jetstream):|^--- PASS:|^ok[[:space:]]' "$tmp/test.log"
grep -q '^--- PASS: TestLiveJetStream ' "$tmp/test.log"
grep -q '^--- PASS: TestLiveNSQ ' "$tmp/test.log"
