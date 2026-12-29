#!/usr/bin/env bash
# Private loopback lab. All broker processes and containers belong to this run.
set -euo pipefail
umask 077
cd "$(dirname "$0")/../../.."
export GOWORK=off GOTOOLCHAIN=local GORACE=atexit_sleep_ms=0
unset M30_LIVE M30_NSQD M4B_TEST_NATS M4B_TEST_NSQ M4B_TEST_NSQ_HTTP M4B_BROKER KAFKA_TEST_LOG
tmp=$(mktemp -d)
containers=()
pids=()
cleanup() {
  for pid in "${pids[@]}"; do kill "$pid" 2>/dev/null || true; done
  for pid in "${pids[@]}"; do wait "$pid" || true; done
  for id in "${containers[@]}"; do docker rm -f "$id" >/dev/null || true; done
  rm -rf -- "$tmp"
}
trap cleanup EXIT
trap 'exit 130' INT TERM
start() {
  local id
  id=$(docker run --rm -d "$@")
  containers=("$id" "${containers[@]}")
}
case "${1:-core}" in
  core)
    python3 .github/checks/core/check-tests.py
    tests=(TestConfigAndCRC32 TestDeliveryFence TestSubjectFilters TestRequireExactSubject
           TestPersistentNames TestLookupInputs)
    ;;
  live)
    [[ $(uname -sm) == "Linux x86_64" ]]
    python3 - <<'PY'
import socket
for port in (14150, 14151, 14160, 14161, 15150, 15151):
    with socket.socket() as sock:
        sock.bind(("127.0.0.1", port))
PY
    start -p 127.0.0.1:19092:9092 \
      -e KAFKA_NODE_ID=1 -e KAFKA_PROCESS_ROLES=broker,controller \
      -e KAFKA_LISTENERS=PLAINTEXT://:9092,CONTROLLER://:9093 \
      -e KAFKA_ADVERTISED_LISTENERS=PLAINTEXT://127.0.0.1:19092 \
      -e KAFKA_LISTENER_SECURITY_PROTOCOL_MAP=CONTROLLER:PLAINTEXT,PLAINTEXT:PLAINTEXT \
      -e KAFKA_CONTROLLER_LISTENER_NAMES=CONTROLLER -e KAFKA_INTER_BROKER_LISTENER_NAME=PLAINTEXT \
      -e KAFKA_CONTROLLER_QUORUM_VOTERS=1@127.0.0.1:9093 \
      -e KAFKA_OFFSETS_TOPIC_REPLICATION_FACTOR=1 -e KAFKA_OFFSETS_TOPIC_NUM_PARTITIONS=1 \
      -e KAFKA_GROUP_INITIAL_REBALANCE_DELAY_MS=0 apache/kafka:3.9.1
    kafka=${containers[0]}
    start -p 127.0.0.1:14222:4222 nats:2.11.8 -js
    # Same archive and checksum as the existing single-node lab.
    curl -fsSL --retry 3 --max-time 120 --proto '=https' \
      https://s3.amazonaws.com/bitly-downloads/nsq/nsq-1.3.0.linux-amd64.go1.21.5.tar.gz -o "$tmp/nsq.tgz"
    (cd "$tmp" && echo 'eeeb62e003ca7c514b6cb6ef1bbe9d3754f14657ef276e3ebb54b5d57bd7988a  nsq.tgz' | sha256sum -c -)
    tar xzf "$tmp/nsq.tgz" -C "$tmp" --strip-components=2 nsq-1.3.0.linux-amd64.go1.21.5/bin/{nsqd,nsqlookupd}
    export M30_NSQD="$tmp/nsqd" M30_LIVE=1 M4B_BROKER=kafka KAFKA_TEST_LOG="$tmp/kafka.log"
    export M4B_TEST_NATS=nats://127.0.0.1:14222 M4B_TEST_NSQ=127.0.0.1:14150 M4B_TEST_NSQ_HTTP=127.0.0.1:14151
    "$tmp/nsqlookupd" --tcp-address=127.0.0.1:14160 --http-address=127.0.0.1:14161 \
      --broadcast-address=127.0.0.1 >"$tmp/lookup.log" 2>&1 &
    pids+=("$!")
    curl --retry 10 --retry-connrefused --retry-delay 1 -fsS http://127.0.0.1:14161/ping
    "$M30_NSQD" --tcp-address="$M4B_TEST_NSQ" --http-address="$M4B_TEST_NSQ_HTTP" --https-address= \
      --lookupd-tcp-address=127.0.0.1:14160 --broadcast-address=127.0.0.1 --node-id=31 \
      --mem-queue-size=0 --sync-every=1 --data-path="$tmp" >"$tmp/nsqd.log" 2>&1 &
    pids+=("$!")
    curl --retry 10 --retry-connrefused --retry-delay 1 -fsS http://127.0.0.1:14151/ping
    kill -0 "${pids[@]}"
    for _ in {1..90}; do
      docker logs "$kafka" >"$KAFKA_TEST_LOG" 2>&1
      if grep -q 'Kafka version: 3.9.1' "$KAFKA_TEST_LOG"; then break; fi
      sleep 1
    done
    grep -q 'Kafka version: 3.9.1' "$KAFKA_TEST_LOG" || { tail -50 "$KAFKA_TEST_LOG"; exit 1; }
    tests=(TestLiveOffsetRecovery TestLivePartitionTransfer TestLiveJetStream TestLiveWildcardGroup
           TestLiveNSQ TestLiveLookupRecovery)
    ;;
  *) echo 'usage: brokers.sh core|live' >&2; exit 2 ;;
esac
pattern=$(IFS='|'; echo "${tests[*]}")
go test -mod=readonly -race -count=1 -timeout=135s -v -run "^($pattern)$" \
  ./queue/kafka ./queue/nats ./queue/nsq | tee "$tmp/results"
for name in "${tests[@]}"; do
  grep -qF -- "--- PASS: $name (" "$tmp/results" || { echo "missing pass: $name" >&2; exit 1; }
done
