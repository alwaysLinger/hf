#!/usr/bin/env bash
set -euo pipefail
: "${M4_KAFKA_HOME:?run setup.sh first}"
home="$M4_KAFKA_HOME/kafka"
lab=$(mktemp -d)
export LOG_DIR="$lab/logs" KAFKA_HEAP_OPTS="-Xms128m -Xmx350m -XX:ActiveProcessorCount=2" KAFKA_JVM_PERFORMANCE_OPTS="-server -XX:+UseG1GC"
python3 - <<'PY'
import socket
a,b=socket.socket(),socket.socket()
a.bind(('127.0.0.1',19092));b.bind(('127.0.0.1',19093))
PY
cat > "$lab/broker.properties" <<EOF
process.roles=broker,controller
node.id=1
controller.quorum.voters=1@127.0.0.1:19093
listeners=PLAINTEXT://127.0.0.1:19092,CONTROLLER://127.0.0.1:19093
advertised.listeners=PLAINTEXT://127.0.0.1:19092
controller.listener.names=CONTROLLER
inter.broker.listener.name=PLAINTEXT
listener.security.protocol.map=PLAINTEXT:PLAINTEXT,CONTROLLER:PLAINTEXT
log.dirs=$lab/store
num.partitions=1
num.io.threads=2
num.network.threads=2
offsets.topic.num.partitions=2
offsets.topic.replication.factor=1
transaction.state.log.replication.factor=1
transaction.state.log.min.isr=1
group.initial.rebalance.delay.ms=100
group.min.session.timeout.ms=1000
auto.create.topics.enable=false
EOF
cleanup(){
  if [[ -n "${pid:-}" ]];then kill -TERM "$pid" 2>/dev/null || true; wait "$pid" || true;fi
  rm -rf -- "$lab"
}
trap cleanup EXIT
id=$(python3 -c 'import uuid,base64; print(base64.urlsafe_b64encode(uuid.uuid4().bytes).decode().strip("="))')
"$home/bin/kafka-storage.sh" format --cluster-id="$id" -c "$lab/broker.properties" >"$lab/format.log"
"$home/bin/kafka-server-start.sh" "$lab/broker.properties" > "$lab/kafka.log" 2>&1 &
pid=$!
for n in {1..200};do
 if grep -q 'Kafka Server started' "$lab/kafka.log" 2>/dev/null;then
    export KAFKA_TEST_LOG="$lab/kafka.log"
    "$@"
    exit
 fi
 if ! kill -0 "$pid" 2>/dev/null;then break;fi
 sleep .2
done
tail -40 "$lab/kafka.log" >&2
exit 2
