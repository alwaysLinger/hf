#!/usr/bin/env bash
# Requires a disposable loopback database initialized by cmd/bridge init.
set -euo pipefail
cd "$(dirname "$0")/../../.."
export GOWORK=off GOTOOLCHAIN=local GORACE=atexit_sleep_ms=0 M3_DB_PORT=13306
unset HF_RPC_NODES HF_RPC_ETCD HF_RPC_CONSUL HF_RPC_NACOS HF_AUDIT_JOBS M3_INJECT M13_CHECKOUT_PHP HF_MYSQL_DSN
tmp=$(mktemp -d)
trap 'rm -rf -- "$tmp"' EXIT
case ${1:-live} in
  live) ;;
  php)
    : "${HYPERF_PHP_HOME:?use an isolated Hyperf v3.2.9 runtime}"
    export M13_CHECKOUT_PHP="$HYPERF_PHP_HOME/bin/php"
    [[ "$HYPERF_PHP_HOME" == /* && -x "$M13_CHECKOUT_PHP" && -f "$HYPERF_PHP_HOME/root/vendor/autoload.php" ]]
    export M5_PROTOBUF_ROOT="$tmp/protocolbuffers-protobuf-php-84b008c"
    zip=${M5_PROTOBUF_ZIP:-"$tmp/protobuf.zip"}
    if [[ -z "${M5_PROTOBUF_ZIP:-}" ]]; then
      curl -fsSL --retry 2 --max-time 120 --proto '=https' \
        https://codeload.github.com/protocolbuffers/protobuf-php/legacy.zip/84b008c23915ed94536737eae46f41ba3bccfe67 -o "$zip"
    fi
    echo "d0837f47442b9487b95485a3d36c524bda4d0f1309288e8934fff21824ea1e43  $zip" | sha256sum -c --quiet -
    python3 -m zipfile -e "$zip" "$tmp"
    "$M13_CHECKOUT_PHP" -r 'echo "PHP ", PHP_VERSION, " Swoole ", swoole_version(), " google/protobuf 4.33.6", PHP_EOL;'
    ;;
  *) echo "usage: bash .github/checks/services/services-grpc.sh [live|php]" >&2; exit 2 ;;
esac
go version
go list -m google.golang.org/grpc google.golang.org/protobuf
go build -mod=readonly -race -o "$tmp/shop" ./cmd/shop
M13_GRPC_SHOP="$tmp/shop" go test -mod=readonly -race -count=1 -timeout=60s -v \
  -run '^TestLiveCheckoutGRPC$' ./modules/checkout | tee "$tmp/results"
grep -q '^--- PASS: TestLiveCheckoutGRPC ' "$tmp/results"
if [[ ${1:-live} == php ]]; then
  grep -q 'Hyperf BaseClient -> Checkout:' "$tmp/results"
fi
