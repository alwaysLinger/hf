#!/usr/bin/env bash
set -euo pipefail
cd "$(dirname "$0")/.."
home="${HYPERF_PHP_HOME:-/tmp/hfphp-app}"
scratch="$(mktemp -d)"
port="$(python3 -c 'import socket;s=socket.socket();s.bind(("127.0.0.1",0));print(s.getsockname()[1]);s.close()')"
export TEMP_REDIS_PASS="$(python3 -c 'import secrets;print(secrets.token_hex(24))')"
printf 'requirepass %s\n' "$TEMP_REDIS_PASS" >"$scratch/redis.conf"
"${REDIS_SERVER:-redis-server}" "$scratch/redis.conf" --port "$port" --bind 127.0.0.1 --save "" --appendonly no --dir "$scratch" >"$scratch/redis.log" 2>&1 &
pid=$!
cleanup() {
  kill -TERM "$pid" 2>/dev/null || true
  wait "$pid" || true
  rm -rf -- "$scratch"
}
trap cleanup EXIT
for ((i=0;i<100;i++));do if grep -q "Ready to accept" "$scratch/redis.log" 2>/dev/null;then break;fi;sleep .04;done
if ! kill -0 "$pid" 2>/dev/null;then cat "$scratch/redis.log";exit 1;fi
"$home/bin/php" queue/legacy.php "$port" "$scratch"
go run ./queue "$scratch"
