#!/usr/bin/env bash
# Private loopback services. Fail if either port is already in use.
set -euo pipefail
cd "$(dirname "$0")/../../.."
export GOWORK=off GOTOOLCHAIN=local GORACE=atexit_sleep_ms=0
export M41_XACK=1 M3_DB_PORT=14000
unset HF_MYSQL_DSN
log=$(mktemp)
mysql=
redis=
cleanup() {
  rm -f -- "$log"
  for id in "$redis" "$mysql"; do
    if [[ -n "$id" ]]; then docker rm -fv "$id" >/dev/null; fi
  done
}
trap cleanup EXIT
mysql=$(docker run -d -p 127.0.0.1:14000:3306 -e MYSQL_RANDOM_ROOT_PASSWORD=yes \
  -e MYSQL_DATABASE=m3test -e MYSQL_USER=m3 -e MYSQL_PASSWORD=m3test mysql:8.4)
redis=$(docker run -d -p 127.0.0.1:16479:6379 redis:8.0)
ready() {
  for _ in {1..60}; do
    if docker exec "$@" >/dev/null 2>&1; then return; fi
    sleep 2
  done
  echo "XACK test service not ready" >&2
  exit 1
}
ready "$mysql" mysql -h127.0.0.1 -um3 -pm3test m3test -e 'SELECT 1'
ready "$redis" redis-cli ping
go version
go test -mod=readonly -race -count=3 -timeout=2m -v -run '^TestM41LostXACK$' ./queue/redisstream | tee "$log"
if grep -q -- '--- SKIP:' "$log"; then exit 1; fi
for test in TestM41LostXACK TestM41LostXACK/shared TestM41LostXACK/exclusive; do
  [[ $(grep -cF -- "--- PASS: $test (" "$log") == 3 ]]
done
echo 'M41 XACK: shared and exclusive replies lost after success, 3 rounds passed'
