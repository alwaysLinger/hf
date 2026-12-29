#!/usr/bin/env bash
# Three combined KRaft controllers/brokers and a race-tested Go client.
# None of the listeners are published on the host.
set -euo pipefail
cd "$(dirname "$0")/../../.."
export GOWORK=off GOTOOLCHAIN=local
tmp=$(mktemp -d)
network=""
brokers=()
cleanup() {
  if [[ -s "$tmp/client" ]]; then docker rm -f "$(cat "$tmp/client")" >/dev/null; fi
  for id in "${brokers[@]}"; do docker rm -f "$id" >/dev/null; done
  if [[ -n "$network" ]]; then docker network rm "$network" >/dev/null; fi
  rm -rf -- "$tmp"
}
trap cleanup EXIT
trap 'exit 130' INT TERM
go version
# Keep the race detector and avoid depending on the Kafka image's libc.
go test -mod=readonly -race -tags netgo,osusergo -ldflags='-linkmode external -extldflags -static' \
  -c -o "$tmp/kafka.test" ./queue/kafka
chmod 755 "$tmp/kafka.test"
network=$(docker network create --internal "hf-kafka-${tmp##*/}")
for node in 1 2 3; do
  brokers[$node]=$(docker run -d --network "$network" --network-alias "broker$node" \
    -e KAFKA_NODE_ID="$node" -e KAFKA_PROCESS_ROLES=broker,controller \
    -e KAFKA_LISTENERS=PLAINTEXT://:9092,CONTROLLER://:9093 \
    -e KAFKA_ADVERTISED_LISTENERS="PLAINTEXT://broker$node:9092" \
    -e KAFKA_LISTENER_SECURITY_PROTOCOL_MAP=CONTROLLER:PLAINTEXT,PLAINTEXT:PLAINTEXT \
    -e KAFKA_CONTROLLER_LISTENER_NAMES=CONTROLLER -e KAFKA_INTER_BROKER_LISTENER_NAME=PLAINTEXT \
    -e KAFKA_CONTROLLER_QUORUM_VOTERS=1@broker1:9093,2@broker2:9093,3@broker3:9093 \
    -e KAFKA_OFFSETS_TOPIC_REPLICATION_FACTOR=3 -e KAFKA_OFFSETS_TOPIC_NUM_PARTITIONS=1 \
    -e KAFKA_MIN_INSYNC_REPLICAS=2 -e KAFKA_GROUP_INITIAL_REBALANCE_DELAY_MS=0 \
    -e KAFKA_HEAP_OPTS="-Xms256m -Xmx384m" apache/kafka:3.9.1)
done
for id in "${brokers[@]}"; do
  for _ in {1..90}; do
    docker logs "$id" >"$tmp/broker.log" 2>&1
    if grep -q 'Kafka version: 3.9.1' "$tmp/broker.log"; then break; fi
    sleep 1
  done
  grep -q 'Kafka version: 3.9.1' "$tmp/broker.log" || { tail -50 "$tmp/broker.log"; exit 1; }
done
# The client reports the live leader. Only the host can terminate that
# broker, using the IDs from this invocation, without exposing Docker.
docker run --cidfile "$tmp/client" --network "$network" --user 65534:65534 \
  --mount "type=bind,source=$tmp/kafka.test,target=/kafka.test,readonly" \
  -e M38_KAFKA=1 --entrypoint /kafka.test apache/kafka:3.9.1 \
  -test.run '^TestM38KafkaFailover$' -test.v -test.count=1 -test.timeout=150s |
  tee "$tmp/results" | while IFS= read -r line; do
    printf '%s\n' "$line"
    if [[ "$line" =~ ^M38-stop-broker=([123])$ ]]; then
      docker kill "${brokers[${BASH_REMATCH[1]}]}" >/dev/null
    fi
  done
[[ $(grep -cE '^M38-stop-broker=[123]$' "$tmp/results") == 1 ]]
[[ $(grep -cF 'peer committed ID=' "$tmp/results") == 4 ]]
grep -q '^--- PASS: TestM38KafkaFailover (' "$tmp/results"
if grep -q -- '--- SKIP:' "$tmp/results"; then exit 1; fi
