#!/usr/bin/env bash
# All integration paths require isolated loopback fixtures.
set -euo pipefail
cd "$(dirname "$0")/../../.."
export GOWORK=off GOTOOLCHAIN=local GORACE=atexit_sleep_ms=0 PYTHONDONTWRITEBYTECODE=1 M3_DB_PORT=13306
unset HF_RPC_NODES HF_RPC_ETCD HF_RPC_CONSUL HF_RPC_NACOS HF_RPC_DEBUG HF_AUDIT_JOBS HF_AUDIT_FAIL
unset HF_HTTP_ADDR HF_HTTP_MAX_JSON_BYTES HF_SHUTDOWN_GRACE M3_INJECT HF_MYSQL_DSN M13_PHP M13_CHECKOUT_PHP M13_GRPC_SHOP
go version
require_passes() {
    if grep -Eq "^[[:space:]]*--- SKIP:" "$log"; then echo "skipped service check" >&2; exit 1; fi
    local name
    for name in "$@"; do
        grep -q "^--- PASS: $name (" "$log" || { echo "missing pass: $name" >&2; exit 1; }
    done
}
case ${1:-core} in
  core)
    log=$(mktemp)
    trap 'rm -f "$log"' EXIT
    go test -race -mod=readonly -count=1 -v ./rpc ./grpc ./telemetry ./modules/checkout ./cmd/hf \
      -run '^Test(Typed|M13|Prometheus|RPCScaffold|SnapshotFailover|PoolFailover|PoolHalfOpen)' | tee "$log"
    require_passes TestTypedInvoke TestTypedBreaker TestPoolFailover TestPoolHalfOpen TestRPCScaffold \
        TestTypedPoolFailover TestTypedPoolProtocol TestTypedPoolAdmission
    ;;
  php)
    : "${HYPERF_PHP_HOME:?provide an isolated Hyperf runtime}"
    "$HYPERF_PHP_HOME/bin/php" -r 'printf("PHP %s / Swoole %s\n",PHP_VERSION,SWOOLE_VERSION);'
    log=$(mktemp)
    trap 'rm -f "$log"' EXIT
    M13_PHP=1 go test -race -mod=readonly -count=1 -timeout=60s -v ./rpc -run '^TestHyperf(Typed(Pool)?|TCPDrain)$' | tee "$log"
    require_passes TestHyperfTyped TestHyperfTypedPool TestHyperfTCPDrain
    timeout 10s "$HYPERF_PHP_HOME/bin/php" .github/checks/services/retry-budget.php
    ;;
  nacos|consul)
    unset M5_DISCOVERY_NACOS M5_DISCOVERY_CONSUL
    if [[ $1 == nacos ]]; then testname='^TestLiveNacosRegistration$'; else testname='^TestLiveConsul(Watch)?$'; fi
    tmp=$(mktemp -d)
    trap 'rm -rf -- "$tmp"' EXIT
    go run -mod=readonly ./cmd/bridge init
    go build -mod=readonly -race -o "$tmp/shop" ./cmd/shop
    bash ".github/checks/services/registry-discovery-$1.sh" bash -euo pipefail -c '
        go test -race -mod=readonly -count=1 -v -timeout=75s ./discovery -run "$3" | tee "$1/registry"
        grep -q "^--- PASS: TestLive" "$1/registry"
        if [[ "$2" == consul ]]; then grep -q "^--- PASS: TestLiveConsulWatch " "$1/registry"; fi
        python3 .github/checks/services/services-flow.py "$1/shop" "$2"
    ' -- "$tmp" "$1" "$testname"
    ;;
  grpc|interop)
    go run -mod=readonly ./cmd/bridge init
    if [[ $1 == grpc ]]; then bash .github/checks/services/services-grpc.sh live; else bash .github/checks/services/services-grpc.sh php; fi
    ;;
  *) echo 'usage: bash .github/checks/services/services-check.sh [core|php|nacos|consul|grpc|interop]' >&2;exit 2 ;;
esac
