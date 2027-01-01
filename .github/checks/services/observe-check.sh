#!/usr/bin/env bash
set -euo pipefail
cd "$(dirname "$0")/../../.."
export GOWORK=off GOTOOLCHAIN=local GORACE=atexit_sleep_ms=0 PYTHONDONTWRITEBYTECODE=1
unset M14_COLLECTOR_URL OTEL_EXPORTER_OTLP_TRACES_ENDPOINT HF_POLICY_KIND HF_POLICY_SOURCE HF_POLICY_TOKEN
unset HF_RPC_NODES HF_RPC_NACOS HF_RPC_CONSUL HF_RPC_ETCD HF_RPC_DEBUG HF_MYSQL_DSN HF_HTTP_ADDR HF_ORDER_DIR
unset M3_INJECT HF_HTTP_MAX_JSON_BYTES HF_AUDIT_JOBS HF_AUDIT_FAIL HF_SHUTDOWN_GRACE HF_JOB_DRIVER HF_JOB_RULE PYTHONOPTIMIZE
go version
case ${1:-core} in
  core)
    go test -race -mod=readonly -count=1 -v ./telemetry/... ./configcenter ./modules/checkout \
      -run '^Test(Bridge|Signals|OTLP(SDK|Validation|Responses|ConcurrentShutdown)|History|File|Center|GroupJSON|GroupRepository|Apollo|RunApolloLifecycle|EtcdMapping|EtcdPrefixRange|PrefixBoundary|Unconditional304|ResumeCancellation|Loop|M14Policy)'
    ;;
  live)
    # Fresh, disposable loopback MySQL and Redis only.
    export M3_DB_PORT=13306
    tmp=$(mktemp -d)
    trap 'rm -rf -- "$tmp"' EXIT
    archive=${M14_COLLECTOR_TGZ:-"$tmp/collector.tgz"}
    if [[ -z "${M14_COLLECTOR_TGZ:-}" ]]; then
      curl -fsSL --proto '=https' --retry 2 --max-time 180 https://github.com/open-telemetry/opentelemetry-collector-releases/releases/download/v0.143.0/otelcol_0.143.0_linux_amd64.tar.gz -o "$archive"
    fi
    echo "9b30c1986e85f17ad71469ab9ec6fc0095c14d90649a930c6daabd44e11a1405  $archive" | sha256sum -c --quiet -
    tar -xzf "$archive" -C "$tmp" otelcol
    "$tmp/otelcol" --version
    go run -mod=readonly ./cmd/bridge init
    go build -mod=readonly -race -o "$tmp/shop" ./cmd/shop
    python3 .github/checks/services/observe-flow.py "$tmp"
    ;;
  *) echo "usage: bash .github/checks/services/observe-check.sh [core|live]" >&2; exit 2 ;;
esac
