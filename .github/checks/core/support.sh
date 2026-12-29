#!/usr/bin/env bash
# One isolated group at a time. Use an unprivileged account for the GTID pair.
set -euo pipefail
cd "$(dirname "$0")/../../.."
if [[ $# != 1 || ! $1 =~ ^(core|live|tmpfs|php|replica|sentinel|xack)$ ]]; then
  echo 'usage: bash .github/checks/core/support.sh core|live|tmpfs|php|replica|sentinel|xack' >&2
  exit 2
fi
mode=$1
export GOWORK=off GOTOOLCHAIN=local GORACE=atexit_sleep_ms=0
unset HF_MYSQL_DSN HF_M12_REDIS_ADDR HF_M12_CRASH_CHILD M3_DB_PORT M4B_LIVE M4B_REDIS_TEST_PORT \
  M8_LIVE M12_REDIS M19_PHP M21_PHP M22_LIVE M36_UPLOAD_TMPFS M37_LIVE M37_SENTINEL M41_XACK M49_EXTERNAL
tmp=$(mktemp -d)
mysql=
redis=
cleanup() {
  local id status=0
  for id in "$redis" "$mysql"; do
    if [[ -n "$id" ]]; then docker rm -fv "$id" >/dev/null || status=1; fi
  done
  rm -rf -- "$tmp"
  if [[ $status != 0 ]]; then exit "$status"; fi
}
trap cleanup EXIT

ready() {
  for _ in {1..60}; do
    if docker exec "$@" >/dev/null 2>&1; then return; fi
    sleep 2
  done
  echo "M49 P0: disposable service not ready" >&2
  exit 1
}

python3 -B .github/checks/core/support.py
go version
if [[ $mode == live ]]; then
  # Fail on occupied ports, never fall back to pre-existing services.
  mysql=$(docker run -d -p 127.0.0.1:13306:3306 -e MYSQL_RANDOM_ROOT_PASSWORD=yes \
    -e MYSQL_DATABASE=m3test -e MYSQL_USER=m3 -e MYSQL_PASSWORD=m3test mysql:8.4)
  redis=$(docker run -d -p 127.0.0.1:16379:6379 redis:8.0)
  ready "$mysql" mysql -h127.0.0.1 -um3 -pm3test m3test -e 'SELECT 1'
  ready "$redis" redis-cli ping
  export M3_DB_PORT=13306 M22_LIVE=1 M37_LIVE=1 M8_LIVE=1 M4B_LIVE=1 M4B_REDIS_TEST_PORT=16379 \
    M12_REDIS=1 HF_M12_REDIS_ADDR=127.0.0.1:16379 M49_EXTERNAL=1
fi

case "$mode" in
  core|live)
    python3 -B .github/checks/core/support.py --select "$mode" > "$tmp/list"
    pattern=$(cut -d: -f2 "$tmp/list" | sort -u | paste -sd'|')
    mapfile -t packages < <(cut -d: -f1 "$tmp/list" | sort -u | sed 's,^,./,')
    [[ -n $pattern && ${#packages[@]} -gt 0 ]]
    go test -p 1 -mod=readonly -race -count=1 -timeout=2m -json -run "^($pattern)$" "${packages[@]}" \
      | python3 -B .github/checks/core/support.py --verify-stream "$mode"
    exit 0 ;;
  php)
    bash .github/checks/application/parity-php.sh | tee "$tmp/log"
    test_name=TestM19HyperfValidation ;;
  replica)
    bash .github/checks/data/database-recovery.sh replica | tee "$tmp/log"
    test_name=TestLiveReplica ;;
  tmpfs)
    bash .github/checks/core/http-recovery.sh tmpfs | tee "$tmp/log"
    test_name=TestM36UploadDiskFull ;;
  sentinel)
    bash .github/checks/messaging/redis-sentinel.sh | tee "$tmp/log"
    test_name=TestM37SentinelFailover ;;
  xack)
    bash .github/checks/messaging/redis-xack.sh | tee "$tmp/log"
    test_name=TestM41LostXACK ;;
esac
# The original scripts also check the fault markers and mode-specific subtests.
rounds=1
if [[ $mode == tmpfs || $mode == xack ]]; then rounds=3; fi
if grep -Eq -- '--- (SKIP|FAIL):' "$tmp/log" || [[ $(grep -c "^--- PASS: $test_name (" "$tmp/log") != "$rounds" ]]; then
  echo "M49 P0: expected $rounds pass(es) for $test_name and no skips" >&2
  exit 1
fi
echo "M49 P0 $mode: $test_name passed $rounds round(s), 0 skips"
