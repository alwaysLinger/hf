#!/usr/bin/env bash
set -euo pipefail
umask 077
out="${1:?usage: bash run.sh NEW_OUTPUT_DIRECTORY}"
mkdir -- "$out"
out=$(cd "$out" && pwd)
here=$(cd "$(dirname "$0")" && pwd)
export GOTOOLCHAIN=local GOWORK=off PYTHONDONTWRITEBYTECODE=1 GORACE=atexit_sleep_ms=0
export HYPERF_PHP_HOME="${HYPERF_PHP_HOME:-/tmp/hfphp-app}"
[[ -r $HYPERF_PHP_HOME/root/vendor/autoload.php && -x $HYPERF_PHP_HOME/bin/php ]]
(cd "$HYPERF_PHP_HOME/hyperf" && sha256sum -c --quiet "$here/upstream.sha256")
[[ "$(uname -sm)" == "Linux x86_64" ]]
tmp=$(mktemp -d)
trap 'rm -rf -- "$tmp"' EXIT
cd "$here"
go vet ./...
go build -race -buildvcs=false -o "$tmp/client" .
timeout 15 "$HYPERF_PHP_HOME/bin/php" -d swoole.use_shortname=Off -d display_errors=stderr client.php > "$out/php.json"
timeout 15 "$tmp/client" > "$out/go.json"
python3 -E - "$out" "$(go env GOVERSION)" <<'PY'
import sys,json,pathlib
directory=pathlib.Path(sys.argv[1])
php,go=(json.loads((directory/(lang+'.json')).read_text()) for lang in ('php','go'))
assert php['registration']==go['registration']==dict(count=2,late=True,after_clear=[0,True,True],reopened=1)
assert len({e['pid'] for e in php['reaped']})==4 and php['parent_jobs']==1
assert php['totals']==go['totals']==[2000,2000]
assert php['missing']==[True]*3 and go['missing'] is True
assert php['retained']==go['retained']==[2000,2000,True]
assert go['children']==[[500,500]]*4 and go['parent_after_exec']==[0,0]
assert go['ipc_sum']==[2000,2000]
summary=dict(ok=True,checks=7,go=sys.argv[2],hyperf="v3.2.9",php_swoole=php['runtime'],fork_shared=php['totals'],go_shared=go['totals'],go_parent_after_exec=go['parent_after_exec'],ipc_sum=go['ipc_sum'])
(directory/'summary.json').write_text(json.dumps(summary,indent=2)+'\n')
print(json.dumps(summary))
PY
