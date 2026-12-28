#!/usr/bin/env bash
# Compile the same instrumented application sources as the independent service.
set -euo pipefail
cd -P "$(dirname "$0")/.."
export GOWORK=off GOTOOLCHAIN=local GORACE=atexit_sleep_ms=0
unset M44_TRACE M44_CALIBRATE
work=$(mktemp -d)
mysql=
cleanup() {
  rm -rf -- "$work"
  if [[ -n $mysql ]]; then docker rm -fv "$mysql" >/dev/null; fi
}
trap cleanup EXIT
cp src/fixtures/{m41/measure,m42/entry,m43/probe,m44/timeline,m45/observe,m46/connect,m46/connect_test}.go.tmpl "$work/"
for patch in src/fixtures/{m43/instrument,m44/timeline,m45/observe,m46/connect}.patch; do
  patch --batch --forward --fuzz=0 -d "$work" -p0 <"$patch"
done
# Pinned workloads retain their original imports. Only rebase the local test copies.
sed -i 's|"github\.com/hyperf/hyperf-go/src/|"github.com/hyperf/hf/src/|g' "$work"/{entry,probe}.go.tmpl
for src in "$work"/*.go.tmpl; do mv "$src" "${src%.tmpl}"; done
mysql=$(docker run -d -p 127.0.0.1::3306 -e MYSQL_RANDOM_ROOT_PASSWORD=yes \
  -e MYSQL_DATABASE=m3test -e MYSQL_USER=m3 -e MYSQL_PASSWORD=m3test mysql:8.4)
addr=$(docker port "$mysql" 3306/tcp)
[[ $addr =~ ^127\.0\.0\.1:[0-9]+$ ]]
export M39_MYSQL_PORT=${addr##*:} M39_REDIS_PORT=0
for i in {1..60}; do
  if docker exec "$mysql" mysql -h127.0.0.1 -um3 -pm3test m3test -e 'SELECT 1' >/dev/null 2>&1; then break; fi
  if [[ $i == 60 ]]; then echo 'M46: calibration database unavailable' >&2; exit 1; fi
  sleep 2
done
go test -race -mod=readonly -count=1 -timeout=90s -v "$work"/*.go | tee "$work/log"
for test in PacketBoundaries IdleLimits Session ConnectCancel; do
  [[ $(grep -c "^--- PASS: TestM46$test (" "$work/log") == 1 ]]
done
echo "M46: MySQL frame boundaries, idle limits, session setup and cancellation passed"
