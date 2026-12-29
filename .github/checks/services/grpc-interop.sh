#!/usr/bin/env bash
# Use the Hyperf runtime installed by archive/m2/verify/php-runtime/setup.sh. Do not mutate its vendor tree.
set -euo pipefail
umask 077
: "${HYPERF_PHP_HOME:?set the absolute Hyperf PHP runtime path}"
[[ "$HYPERF_PHP_HOME" == /* && -x "$HYPERF_PHP_HOME/bin/php" && -f "$HYPERF_PHP_HOME/root/vendor/autoload.php" ]]
cd "$(dirname "$0")/../../.."
tmp=$(mktemp -d)
trap 'rm -rf -- "$tmp"' EXIT
export GOTOOLCHAIN=local GOWORK=off GORACE=atexit_sleep_ms=0
export M5_GRPC_PHP="$HYPERF_PHP_HOME/bin/php"
export M5_PROTOBUF_ROOT="$tmp/protocolbuffers-protobuf-php-84b008c"
zip=${M5_PROTOBUF_ZIP:-"$tmp/protobuf.zip"}
if [[ -z "${M5_PROTOBUF_ZIP:-}" ]]; then
    curl -fsSL --retry 2 --max-time 120 --proto '=https' \
      https://codeload.github.com/protocolbuffers/protobuf-php/legacy.zip/84b008c23915ed94536737eae46f41ba3bccfe67 -o "$zip"
fi
echo "d0837f47442b9487b95485a3d36c524bda4d0f1309288e8934fff21824ea1e43  $zip" | sha256sum -c --quiet -
python3 -m zipfile -e "$zip" "$tmp"
(
    cd "$HYPERF_PHP_HOME/hyperf/src"
    sha256sum -c --quiet <<'SUMS'
36ccd6f2abab71793d42ddac38f7bfce263744773541642a0e2a87f030fef7eb  grpc/src/Parser.php
9a654e1052b76748c837b7a0f85972fb16765f14b79661f5d7fd63943ba0f471  grpc-client/src/BaseClient.php
2b34348a57479918a0842c3fa5b8bc3108dc1c7fc9360bd6e4911b845627fb1e  grpc-server/src/CoreMiddleware.php
a502350a23e05bdebee7befad7ecca297127eb04f5a02f447461ce11fd13757b  resource-grpc/src/GrpcResponse.php
SUMS
)
go version
go list -m google.golang.org/grpc google.golang.org/protobuf
echo 'Hyperf v3.2.9 | google/protobuf PHP v4.33.6'
go vet -mod=readonly ./grpc ./httpclient
go test -mod=readonly -race -cover -count=1 -timeout=60s -v ./grpc ./httpclient | tee "$tmp/results"
for name in TestHyperfFrame TestHyperfCallsGo TestGoCallsHyperf TestHTTP2Multiplex; do
    grep -q "^--- PASS: $name " "$tmp/results"
done
