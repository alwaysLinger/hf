#!/usr/bin/env bash
set -euo pipefail
umask 077
cd "$(dirname "$0")/../../.."
export GOWORK=off GOTOOLCHAIN=local GORACE=atexit_sleep_ms=0
unset M31_LIVE M14_COLLECTOR_URL HF_MYSQL_DSN SENTRY_DSN OTEL_EXPORTER_OTLP_TRACES_ENDPOINT
tmp=$(mktemp -d)
containers=()
pid=
cleanup() {
  if [[ -n "$pid" ]]; then kill "$pid" 2>/dev/null || true; wait "$pid" || true; fi
  for id in "${containers[@]}"; do docker rm -f "$id" >/dev/null || true; done
  rm -rf -- "$tmp"
}
trap cleanup EXIT
trap 'exit 130' INT TERM
start() {
  local id
  id=$(docker run --rm -d "$@")
  containers+=("$id")
}
case "${1:-core}" in
  core)
    python3 .github/checks/core/check-tests.py
    tests=(TestBridge TestBridgeMixedParents TestOTLPSDK TestDelayedTrace TestSignalsPrometheus
           TestSignalsConcurrent TestGuardSignals TestSignalsCorrelation TestSignalsRecorder
           TestReportFailures TestSentryEnvelope TestSentryBackpressure TestSentryShutdown)
    ;;
  live)
    export M31_LIVE=1 M3_DB_PORT=13306 M14_COLLECTOR_URL=http://127.0.0.1:14318/v1/traces
    start -p 127.0.0.1:13306:3306 -e MYSQL_RANDOM_ROOT_PASSWORD=yes -e MYSQL_DATABASE=m3test \
      -e MYSQL_USER=m3 -e MYSQL_PASSWORD=m3test mysql:8.4
    start -p 127.0.0.1:16379:6379 redis:8.0
    curl -fsSL --proto '=https' --retry 3 --max-time 180 \
      https://github.com/open-telemetry/opentelemetry-collector-releases/releases/download/v0.143.0/otelcol_0.143.0_linux_amd64.tar.gz -o "$tmp/collector.tgz"
    echo "9b30c1986e85f17ad71469ab9ec6fc0095c14d90649a930c6daabd44e11a1405  $tmp/collector.tgz" | sha256sum -c -
    tar -xzf "$tmp/collector.tgz" -C "$tmp" otelcol
    cat >"$tmp/config.yaml" <<EOF
receivers:
  otlp:
    protocols:
      http:
        endpoint: 127.0.0.1:14318
exporters:
  file:
    path: $tmp/traces.json
    flush_interval: 100ms
service:
  telemetry:
    metrics:
      level: none
  pipelines:
    traces:
      receivers: [otlp]
      exporters: [file]
EOF
    "$tmp/otelcol" --config "$tmp/config.yaml" >"$tmp/collector.log" 2>&1 &
    pid=$!
    for _ in {1..60}; do
      if docker exec "${containers[0]}" mysql -h127.0.0.1 -um3 -pm3test m3test -e 'SELECT 1' >/dev/null 2>&1; then break; fi
      sleep 1
    done
    docker exec "${containers[1]}" redis-cli ping
    curl -sS --retry 10 --retry-connrefused --retry-delay 1 "$M14_COLLECTOR_URL" >/dev/null
    kill -0 "$pid" || { cat "$tmp/collector.log"; exit 1; }
    tests=(TestLiveQueueTrace TestOTLPCollector)
    ;;
  *) echo 'usage: telemetry.sh core|live' >&2; exit 2 ;;
esac
pattern=$(IFS='|'; echo "${tests[*]}")
go test -mod=readonly -race -count=1 -timeout=100s -v -run "^($pattern)$" \
  ./telemetry/... ./sentry ./web | tee "$tmp/results"
for name in "${tests[@]}"; do
  grep -qF -- "--- PASS: $name (" "$tmp/results" || { echo "missing pass: $name" >&2; exit 1; }
done
if [[ -n "$pid" ]]; then
  kill -TERM "$pid"
  wait "$pid"
  pid=
  python3 - "$tmp/traces.json" <<'PY'
import json, pathlib, sys
data = pathlib.Path(sys.argv[1]).read_text()
spans = [s for line in data.splitlines() for r in json.loads(line)["resourceSpans"]
         for scope in r["scopeSpans"] for s in scope["spans"] if s["traceId"] == "1" * 32]
expected = ["http", "producer", "consumer", "client", "attempt", "server", "sql"]
if len(spans) != 7 or "do-not-send" in data or "private-query" in data or "job-00" in data:
    raise SystemExit("unexpected collector count or unsafe telemetry")
parent = "2" * 16
for role in expected:
    span, = [s for s in spans if s["name"] == "hf." + role]
    if span["parentSpanId"] != parent:
        raise SystemExit("broken parent at " + role)
    parent = span["spanId"]
print("Collector confirmed 7 linked spans, no unsampled job or sensitive payload")
PY
fi
