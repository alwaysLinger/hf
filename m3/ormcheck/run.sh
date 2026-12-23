#!/usr/bin/env bash
set -euo pipefail
out="${1:?new output directory}"
mkdir -- "$out"
out="$(cd "$out" && pwd)"
cd -- "$(dirname -- "$0")"
export HYPERF_PHP_HOME="${HYPERF_PHP_HOME:-/tmp/hfphp-app}"
export GOWORK=off GOTOOLCHAIN=local GOPROXY=off
tmp="$(mktemp -d)"
trap 'rm -rf -- "$tmp"' EXIT
cp go.mod go.sum main.go "$tmp/"
mkdir -p "$tmp"/vendor/{github.com/go-sql-driver,filippo.io}
cp -R ../vendor/github.com/go-sql-driver/mysql "$tmp/vendor/github.com/go-sql-driver/"
cp -R ../vendor/filippo.io/edwards25519 "$tmp/vendor/filippo.io/"
awk '/^# / {emit=($2=="filippo.io/edwards25519" || $2=="github.com/go-sql-driver/mysql")} emit' ../vendor/modules.txt > "$tmp/vendor/modules.txt"
"$HYPERF_PHP_HOME/bin/php" -d swoole.use_shortname=Off probe.php > "$out/php.json"
(cd "$tmp"; go vet -mod=vendor ./...; go run -mod=vendor -buildvcs=false -race .) > "$out/go.json"
python3 - "$out" <<'PY'
import json,pathlib,sys
folder=pathlib.Path(sys.argv[1])
php,go=[json.loads((folder/(side+'.json')).read_text())['result'] for side in ('php','go')]
assert __debug__ and json.dumps(php,sort_keys=True)==json.dumps(go,sort_keys=True)
assert php['registrations']==1 and php['count']==1 and php['bulk']==[]
assert php['insert']==['hook.created','listener.created'] and php['update']==['hook.updated','listener.updated']
assert [[row['id'] for row in page['data']] for page in php['pages']]==[[1,2],[3,4],[5],[],[]]
assert [p['total'] for p in php['pages']]==[5,5,5,5,0] and php['pages'][-1]['last_page']==1
assert php['pages'][0]['data'][0]['qty']==12
print('5 pages aligned. Repeated registration deduplicated. Model insert/update hooks and bulk bypass matched.')
PY
