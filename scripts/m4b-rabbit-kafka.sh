#!/usr/bin/env bash
# Run the exported drivers against disposable loopback brokers. No PHP runtime required.
set -euo pipefail
umask 077
cd "$(dirname "$0")/.."
[[ "$(uname -sm)" == "Linux x86_64" ]] || { echo 'The M4-B broker lab requires Linux x86-64.' >&2; exit 2; }
root="$PWD"
# The M12 test adds a second, independent queue/topic on each lab broker.
target=all
extra=()
if [[ ${1:-} == m12 ]]; then
    : "${HF_M12_REDIS_ADDR:?use scripts/m12-brokers.sh to supply disposable Redis}"
    target=${2:-all}
    case "$target" in rabbit|kafka|all) ;; *) exit 2 ;; esac
    extra=(-p=1 -run '^Test(LiveTransport|LiveMandatoryAndRecovery|LiveOffsetRecovery|InvalidConfig|ConfigAndCRC32)$' ./src/queue/reliable)
fi
tmp=$(mktemp -d)
trap 'rm -rf -- "$tmp"' EXIT
trap 'exit 130' INT TERM
if [[ "$target" != kafka && -z "${M4_RABBIT_HOME:-}" ]]; then
    export M4_RABBIT_HOME="$tmp/rabbit"
    mkdir -p "$M4_RABBIT_HOME"/{base,pkg}
    ( cd "$M4_RABBIT_HOME"
      python3 "$root/src/labs/rabbit/fetch.py" "$root/src/labs/rabbit/packages.sha256" )
fi
if [[ "$target" != rabbit && -z "${M4_KAFKA_HOME:-}" ]]; then
    export M4_KAFKA_HOME="$tmp/kafka"
    mkdir "$M4_KAFKA_HOME"
    ( cd "$M4_KAFKA_HOME"
      curl -fsSL --retry 2 --max-time 300 --proto '=https' \
          https://archive.apache.org/dist/kafka/3.9.1/kafka_2.13-3.9.1.tgz -o kafka.tgz
      echo '1ea204ba73411737a275429ca976d440f007ff0957b90b19be41dc5a4bae52617267769be9f0b5791714d0b3c4c760605bd426faea39edd90763585523fa2cfe  kafka.tgz' | sha512sum -c -
      tar -xzf kafka.tgz
      ln -s kafka_2.13-3.9.1 kafka )
fi
[[ ( "$target" == kafka || -d "${M4_RABBIT_HOME:-}/base/usr/lib/rabbitmq" ) &&
   ( "$target" == rabbit || -x "${M4_KAFKA_HOME:-}/kafka/bin/kafka-server-start.sh" ) ]] || {
    echo "Install the two broker runtimes first (plans/m4-b/docs/brokers.md)." >&2
    exit 2
}
export GOWORK=off GOTOOLCHAIN=local PYTHONDONTWRITEBYTECODE=1 GORACE=atexit_sleep_ms=0
go version
go vet -mod=readonly ./src/queue/rabbit ./src/queue/kafka
if [[ "$target" != kafka ]]; then
    M4B_BROKER=rabbit M12_DRIVER=rabbit python3 src/labs/rabbit/lab.py \
        go test -mod=readonly -race -count=1 -timeout=60s -v "${extra[@]}" ./src/queue/rabbit
fi
if [[ "$target" != rabbit ]]; then
    M4B_BROKER=kafka M12_DRIVER=kafka bash src/labs/kafka/broker.sh \
        go test -mod=readonly -race -count=1 -timeout=90s -v "${extra[@]}" ./src/queue/kafka
fi
