#!/usr/bin/env bash
# Run the exported drivers against disposable loopback brokers. No PHP runtime required.
set -euo pipefail
umask 077
cd "$(dirname "$0")/.."
[[ "$(uname -sm)" == "Linux x86_64" ]] || { echo 'The M4-B broker lab requires Linux x86-64.' >&2; exit 2; }
root="$PWD"
tmp=$(mktemp -d)
trap 'rm -rf -- "$tmp"' EXIT
trap 'exit 130' INT TERM
if [[ -z "${M4_RABBIT_HOME:-}" ]]; then
    export M4_RABBIT_HOME="$tmp/rabbit"
    mkdir -p "$M4_RABBIT_HOME"/{base,pkg}
    ( cd "$M4_RABBIT_HOME"
      python3 "$root/src/labs/rabbit/fetch.py" "$root/src/labs/rabbit/packages.sha256" )
fi
if [[ -z "${M4_KAFKA_HOME:-}" ]]; then
    export M4_KAFKA_HOME="$tmp/kafka"
    mkdir "$M4_KAFKA_HOME"
    ( cd "$M4_KAFKA_HOME"
      curl -fsSL --retry 2 --max-time 300 --proto '=https' \
          https://archive.apache.org/dist/kafka/3.9.1/kafka_2.13-3.9.1.tgz -o kafka.tgz
      echo '1ea204ba73411737a275429ca976d440f007ff0957b90b19be41dc5a4bae52617267769be9f0b5791714d0b3c4c760605bd426faea39edd90763585523fa2cfe  kafka.tgz' | sha512sum -c -
      tar -xzf kafka.tgz
      ln -s kafka_2.13-3.9.1 kafka )
fi
[[ -d "$M4_RABBIT_HOME/base/usr/lib/rabbitmq" && -x "$M4_KAFKA_HOME/kafka/bin/kafka-server-start.sh" ]] || {
    echo "Install the two broker runtimes first (docs/m4-b/brokers.md)." >&2
    exit 2
}
export GOWORK=off GOTOOLCHAIN=local PYTHONDONTWRITEBYTECODE=1 GORACE=atexit_sleep_ms=0
go version
go vet -mod=readonly ./src/queue/rabbit ./src/queue/kafka
M4B_BROKER=rabbit python3 src/labs/rabbit/lab.py \
    go test -mod=readonly -race -count=1 -timeout=60s -v ./src/queue/rabbit
M4B_BROKER=kafka bash src/labs/kafka/broker.sh \
    go test -mod=readonly -race -count=1 -timeout=90s -v ./src/queue/kafka
