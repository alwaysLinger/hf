#!/usr/bin/env bash
set -euo pipefail
cd "$(dirname "$0")/.."
source lab/fixture.env
tmp="$(mktemp -d)"
trap 'rm -rf -- "$tmp"' EXIT
export HGC_BIN="$tmp/bin"
mkdir "$tmp/bin" "$tmp/tree"
cp -R engine app go.mod go.sum scaffold domain "$tmp/tree/"
cp lab/before/http-media.go.txt "$tmp/tree/engine/http.go"
(
 cd "$tmp/tree"
 for m in manual kit;do go build -o "$HGC_BIN/$m" "./app/$m";done
 "$HGC_BIN/kit" migrate
)
PYTHONPATH=lab python3 - <<'PY'
from accept import Trial, read, check, base, json
orig=read('raw.json')['baseline']
for mode in ('manual','kit'):
    rows=[]
    t=Trial(mode,'legacy')
    with t.server():
        for x in orig['requests']+orig['non_json']:
            status,body,_,ct=t.get('POST',x['path'],x['body'])
            expected=json.loads(x['raw']) if x['content_type'].startswith('application/json') else x['raw']
            check(status==x['status'] and json.dumps(body,sort_keys=True)==json.dumps(expected,sort_keys=True),x['case'])
            rows.append(dict(case=x['case'],status=status,go=ct,php=x['content_type'],exact=ct==x['content_type']))
    wrong=[r for r in rows if not r['exact']]
    check(len(rows)==53 and len(wrong)==20 and all(r['go']=='application/json' and r['php']=='application/json; charset=utf-8' for r in wrong),wrong)
    (base/'before'/('headers-'+mode+'.json')).write_text(json.dumps(rows,indent=2)+'\n')
    print(mode,'old Content-Type exact',len(rows)-len(wrong),'/',len(rows))
PY
