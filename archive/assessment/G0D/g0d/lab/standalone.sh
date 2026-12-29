#!/usr/bin/env bash
# Verify that the exported files also run the application without the parent module.
set -euo pipefail
cd "$(dirname "$0")/.."
export G0C_ROOT="$(realpath "${G0C_ROOT:-../g0c}")"
export G0C_MYSQL_HOME="${G0D_MYSQL_HOME:-$(pwd)/../workg0d/source-mysql}"
export GOWORK=off GOTOOLCHAIN=local REDIS_BIN="${REDIS_BIN:-redis-server}"
tmp="$(mktemp -d)"
trap 'rm -rf -- "$tmp"' EXIT
export HGC_BIN="$tmp/bin"
mkdir "$tmp/bin" "$tmp/mysql"
sed 's/33417/33419/g' "$G0C_ROOT/lab/mysql/mysql.sh" >"$tmp/mysql/mysql.sh"
cp "$G0C_ROOT/lab/mysql/packages.sha256" "$tmp/mysql/"
for mode in one two; do
 if [[ $mode = one ]]; then module=example.net/pricing/inquiry; else module=corp.example.org/customer/contact/v2; fi
 python3 -B lab/starter/copy_app.py "$G0C_ROOT" "$module" "$tmp/$mode"
 (cd "$tmp/$mode";go build -buildvcs=false -mod=readonly -o "$HGC_BIN/$mode" ./cmd/leads;go version -m "$HGC_BIN/$mode" | grep -F "$module/cmd/leads")
done
export HGC_DSN='g0c:localtest@tcp(127.0.0.1:33419)/g0c?timeout=2s&readTimeout=4s&writeTimeout=4s'
export HGC_NS="s_$(date +%s)_$RANDOM" HGC_REDIS="" HGC_LEGACY=0
export PYTHONDONTWRITEBYTECODE=1 PYTHONPATH="$G0C_ROOT/lab"
bash "$tmp/mysql/mysql.sh" run python3 - <<'PY'
import accept,tempfile,os,json,subprocess
from pathlib import Path
out=Path('raw/standalone')
out.mkdir(exist_ok=True)
accept.out=out
(out/'children.log').write_text('')
counts={}
for mode in ('one','two'):
    subprocess.run([os.environ['HGC_BIN']+'/'+mode,'migrate'],check=True)
    with tempfile.TemporaryDirectory() as scratch:
        for name,n in [('run',33),('legacy',58),('migration',11)]:
            port=accept.port()
            s=accept.Trial(mode,name,port if name=='run' else None)
            r=s.run(port,scratch) if name=='run' else getattr(s,name)()
            if len(r['assertions'])!=n:raise RuntimeError('unexpected assertion count')
            (out/(mode+'-'+name+'.json')).write_text(json.dumps(r,ensure_ascii=False,indent=2)+'\n')
            counts[mode+'-'+name]=n
print(counts)
(out/'counts.json').write_text(json.dumps(counts,indent=2)+'\n')
PY
