#!/usr/bin/env bash
# Reproduce the two historical failures in a separate source copy.
set -euo pipefail
cd "$(dirname "$0")/.."
source lab/fixture.env
tmp="$(mktemp -d)"
trap 'rm -rf -- "$tmp"' EXIT
export HGC_BIN="$tmp/bin" HGC_INTEGRATION=1
mkdir "$tmp/bin" "$tmp/tree"
cp -R engine app go.mod go.sum scaffold domain "$tmp/tree/"
for name in store queue http run;do cp "lab/before/$name.go.txt" "$tmp/tree/engine/$name.go";done
(
 cd "$tmp/tree"
 for h in manual kit;do go build -o "$HGC_BIN/$h" "./app/$h";done
 "$HGC_BIN/kit" migrate
)
python3 lab/address.py --initial
cp lab/before/claim-original.go.txt "$tmp/tree/engine/queue.go"
cp engine/store.go engine/http.go engine/run.go "$tmp/tree/engine/"
log="$PWD/lab/before/repeat30.log"
if (cd "$tmp/tree" && go test -v -timeout=90s -count=30 -run '^TestQueueConcurrentClaimsAndOrdering$' ./engine) > "$log" 2>&1;then
 echo 'Historical concurrency symptom not observed in this run.'
else
 grep -q 'no rows in result set' "$log" || { tail -10 "$log";exit 1; }
fi
echo 'Historical concurrent-claim failures observed:'
grep -c '^--- FAIL' "$log" || true
