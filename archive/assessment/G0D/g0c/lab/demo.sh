#!/usr/bin/env bash
# Run inside: bash lab/mysql/mysql.sh run bash lab/demo.sh
set -euo pipefail
cd "$(dirname "$0")/.."
source lab/fixture.env
export HGC_ADDR="127.0.0.1:$(python3 -c 'import socket;s=socket.socket();s.bind(("127.0.0.1",0));print(s.getsockname()[1])')"
work="$(mktemp -d)"
pid=""
cleanup(){
  if [[ -n "$pid" ]]; then kill "$pid" 2>/dev/null || true; wait "$pid" || true; fi
  rm -rf -- "$work"
}
trap cleanup EXIT
go run ./cmd/hgc check app/kit
go build -o "$work/demo" ./app/kit
"$work/demo" migrate
"$work/demo" serve &
pid=$!
url="http://$HGC_ADDR"
for i in {1..100}; do
  if curl -fs "$url/health" >/dev/null; then break; fi
  sleep 0.05
done
kill -0 "$pid"
call(){
  curl -fsS --max-time 5 -H 'X-Tenant-B64: YQ' -H 'Content-Type: application/json' "$@"
}
call "$url/v1/leads" -d '{"id":"L","title":"咨询"}'
call "$url/v1/leads/L/withdraw" -d '{"version":1,"reason":"已租出"}'
echo '{"tenant":"a","id":"L","version":2,"reason":"误操作"}' | "$work/demo" apply restore
call "$url/v1/leads/L"
for i in {1..4}; do "$work/demo" once; done
"$work/demo" dump | python3 -c '
import json,sys
data=json.load(sys.stdin)
assert len(data["leads"])==1 and data["leads"][0]["state"]=="active"
assert [(e["operation"],e["version"],e["attempts"],e["delivered"],e["done"]) for e in data["events"]]==[(n,i,1,True,True) for i,n in enumerate(["create","withdraw","restore"],1)]
print(json.dumps(data,ensure_ascii=False,indent=2))'

