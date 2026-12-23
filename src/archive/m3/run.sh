#!/usr/bin/env bash
# Start only inside the isolated local lab. The schema and order IDs must be fresh.
set -euo pipefail
umask 077
cd "$(dirname -- "$0")"
out="${1:?bash run.sh NEW_OUTPUT_DIR [--tidb]}"
case "${2:-}" in --tidb) ports=(13306 14000);; '') ports=(13306);; *) echo "bad engine option" >&2; exit 2;; esac
mkdir "$out"
out=$(cd "$out" && pwd)
bin=$(mktemp -d)
trap 'rm -rf -- "$bin"' EXIT
export GOTOOLCHAIN=local GOWORK=off GOPROXY=off GOFLAGS="-buildvcs=false -p=3" GOMAXPROCS=3 GORACE="atexit_sleep_ms=0" PYTHONDONTWRITEBYTECODE=1
export M3_DB_USER=m3 M3_DB_PASS=m3test M3_DB_NAME=m3test M3_REDIS_PORT=16379
unset M3_LIVE M3_DSN M3_POOL_TEST_DSN M3_REDIS_POOL_TEST M3_INJECT
go version | tee "$out/go-version.txt"
go vet ./... 2>&1 | tee "$out/vet.log"
go test -race -count=2 ./... 2>&1 | tee "$out/unit.log"
go build -o "$bin/hf" ./cmd/hf
"$bin/hf" check . | tee "$out/hf.log"
go build -race -o "$bin/" ./cmd/extended ./cmd/shop ./cmd/bridge ./poolguard/cmd/probe ./poolguard/cmd/redisprobe
"$bin/redisprobe" > "$out/redis-pool.json"
for port in "${ports[@]}";do
    name=mysql; if [[ $port == 14000 ]];then name=tidb;fi
    export M3_DB_PORT="$port"
    export M3_DSN="m3:m3test@tcp(127.0.0.1:$port)/m3test?parseTime=true&loc=UTC"
    python3 verify/compare.py "$bin" "$out/$name"
    "$bin/probe" >"$out/$name/go-pool.json" 2>"$out/$name/go-pool.stderr"
    M3_POOL_TEST_DSN="$M3_DSN" M3_REDIS_POOL_TEST=1 M3_LIVE=1 go test -v -race -count=1 ./data ./poolguard/... 2>&1 | tee "$out/$name/live.log"
    "$bin/shop" drain > "$out/$name/ack-recovery.json"
    echo '{"id":"780"}' | "$bin/bridge" status > "$out/$name/ack-status.json"
    python3 - "$out/$name" <<'PY'
import json,sys,pathlib
base=pathlib.Path(sys.argv[1])
def read(k):return json.loads((base/(k+'.json')).read_text())
if read('ack-recovery')['processed']!=1 or read('ack-status')['sent']!=1 or read('ack-status')['outbox']!=1:raise RuntimeError('unknown commit was not recovered')
PY
done
python3 verify/audit.py "$out"

