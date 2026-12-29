#!/usr/bin/env bash
# Disposable quorum queue and MySQL inbox. Only AMQP and SQL use host loopback.
set -euo pipefail
cd "$(dirname "$0")/../../.."
export GOWORK=off GOTOOLCHAIN=local GORACE=atexit_sleep_ms=0
tmp=$(mktemp -d)
network=""
nodes=()
cleanup() {
  for id in "${nodes[@]}"; do docker rm -fv "$id" >/dev/null || true; done
  if [[ -n "$network" ]]; then docker network rm "$network" >/dev/null || true; fi
  rm -rf -- "$tmp"
}
trap cleanup EXIT
trap 'exit 130' INT TERM
go version
go test -mod=readonly -race -c -o "$tmp/rabbit.test" ./queue/rabbit
network=$(docker network create "hf-rabbit-${tmp##*/}")
nodes[0]=$(docker run -d -p 127.0.0.1:13306:3306 -e MYSQL_RANDOM_ROOT_PASSWORD=yes \
  -e MYSQL_DATABASE=m3test -e MYSQL_USER=m3 -e MYSQL_PASSWORD=m3test mysql:8.4)
RABBITMQ_ERLANG_COOKIE=$(openssl rand -hex 24)
RABBITMQ_DEFAULT_PASS=$(openssl rand -hex 24)
export RABBITMQ_ERLANG_COOKIE RABBITMQ_DEFAULT_PASS
cat > "$tmp/queue.conf" <<'CONF'
default_queue_type = quorum
queue_leader_locator = client-local
collect_statistics_interval = 1000
CONF
chmod 644 "$tmp/queue.conf"
for n in 1 2 3; do
  nodes[$n]=$(docker run -d --network "$network" --hostname "r$n" --network-alias "r$n" \
    -e RABBITMQ_DEFAULT_USER=hf38 -e RABBITMQ_DEFAULT_PASS -e RABBITMQ_ERLANG_COOKIE \
    -e 'ERL_FLAGS=+S 2:2' -p "127.0.0.1:$((18560+n)):5672" \
    --mount "type=bind,source=$tmp/queue.conf,target=/etc/rabbitmq/conf.d/38.conf,readonly" rabbitmq:4.1)
done
ready() {
  for _ in {1..45}; do
    if docker exec "$@" >/dev/null 2>&1; then return; fi
    sleep 2
  done
  echo "M38 service not ready" >&2
  exit 1
}
ready "${nodes[0]}" mysql -h127.0.0.1 -um3 -pm3test m3test -e 'SELECT 1'
for n in 1 2 3; do
  ready "${nodes[$n]}" rabbitmq-diagnostics -q check_running
  if [[ $n != 1 ]]; then docker exec "${nodes[$n]}" rabbitmqctl -q join_cluster rabbit@r1; fi
done
# Check membership and the broker's own counters on both sides of the election.
topology() {
  for _ in {1..12}; do
    if docker exec "${nodes[2]}" rabbitmqctl -q list_queues name type leader online \
        messages_ready messages_unacknowledged consumers --formatter=json > "$tmp/state" &&
       python3 - "$1" "$tmp/state" <<'PY'
import json, sys
q, = json.load(open(sys.argv[2]))
peers = {"rabbit@r2", "rabbit@r3"}
before = sys.argv[1] == "before"
online = peers if sys.argv[1] in ("elected", "after") else peers | {"rabbit@r1"}
leader = {"rabbit@r1"} if before else peers
counts = (q["messages_ready"], q["messages_unacknowledged"], q["consumers"])
ok = (q["name"] == "m38" and q["type"] == "quorum" and q["leader"] in leader
      and set(q["online"]) == online)
if sys.argv[1] != "elected":
    ok = ok and counts == ((2, 1, 1) if before else (0, 0, 0))
sys.exit(0 if ok else 1)
PY
    then cat "$tmp/state"; return; fi
    sleep 1
  done
  cat "$tmp/state" >&2
  exit 1
}
M38_RABBIT="$tmp/elected" M38_RABBIT_PASSWORD="$RABBITMQ_DEFAULT_PASS" M3_DB_PORT=13306 \
  "$tmp/rabbit.test" -test.v -test.run '^TestM38QuorumFailover$' -test.count=1 -test.timeout=120s |
  tee "$tmp/results" | while IFS= read -r line; do
    printf '%s\n' "$line"
    if [[ "$line" == M38-stop-rabbit=r1 ]]; then
      topology before
      docker kill "${nodes[1]}" >/dev/null
      topology elected
      touch "$tmp/elected"
    fi
  done
[[ $(grep -cx 'M38-stop-rabbit=r1' "$tmp/results") == 1 ]]
grep -q '^--- PASS: TestM38QuorumFailover (' "$tmp/results"
if grep -q -- '--- SKIP:' "$tmp/results"; then exit 1; fi
topology after
# Rejoining the old node must not put any settled delivery back on the queue.
docker start "${nodes[1]}" >/dev/null
ready "${nodes[1]}" rabbitmq-diagnostics -q check_running
topology restored
