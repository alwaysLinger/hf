#!/usr/bin/env bash
set -euo pipefail
cd "$(dirname "$0")/.."
export GOMAXPROCS="${GOMAXPROCS:-2}" GOFLAGS="-buildvcs=false -p=2" GOTOOLCHAIN=local
export HGC_DSN='g0c:localtest@tcp(127.0.0.1:33417)/g0c?timeout=2s&readTimeout=4s&writeTimeout=4s'
export HGC_NS="trial_$(date +%s)_$RANDOM"
export HGC_REDIS="" HGC_INTEGRATION=1 HGC_LEGACY=0
export REDIS_BIN="${REDIS_BIN:-redis-server}"
export HGC_BIN="$(mktemp -d)"
cleanup(){ rm -rf -- "$HGC_BIN"; }
trap cleanup EXIT
mkdir -p lab/raw
go version >lab/raw/runtime.txt
"$REDIS_BIN" --version >>lab/raw/runtime.txt
bash lab/mysql/mysql.sh check >>lab/raw/runtime.txt
go build -o "$HGC_BIN/hgc" ./cmd/hgc
for mode in manual kit; do
 go build -o "$HGC_BIN/$mode" "./app/$mode"
done
"$HGC_BIN/kit" migrate
"$HGC_BIN/manual" migrate
"$HGC_BIN/hgc" check app/kit
sha256sum -c lab/ai/freeze.sha256
python3 lab/accept.py
python3 lab/address.py
python3 lab/fresh.py
go test -timeout=90s -v -count=100 -run "^TestQueueConcurrentClaimsAndOrdering$" ./engine >lab/raw/repeat100.log 2>&1 || { tail -20 lab/raw/repeat100.log; exit 1; }
go test -timeout=90s -v -count=1 ./engine >lab/raw/queue.log 2>&1 || { tail -50 lab/raw/queue.log; exit 1; }
if [[ "${RACE:-1}" == 1 ]]; then
 go test -race -timeout=120s -v -count=1 ./engine ./scaffold ./cmd/hgc ./app/... >lab/raw/race.log 2>&1 || { tail -50 lab/raw/race.log; exit 1; }
fi
echo 'G0-C OK'
