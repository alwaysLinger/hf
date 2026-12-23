#!/usr/bin/env bash
set -euo pipefail
export GOWORK=off GOTOOLCHAIN=local
out="${1:?usage: run.sh NEW_OUTPUT_DIRECTORY}"
mkdir -- "$out"
out="$(cd -- "$out" && pwd)"
here="$(cd -- "$(dirname -- "$0")" && pwd)"
cd "$here"
export HYPERF_PHP_HOME="${HYPERF_PHP_HOME:-/tmp/hfphp-app}"
php=("$HYPERF_PHP_HOME/bin/php" -d swoole.use_shortname=Off -d display_errors=stderr)
(cd "$HYPERF_PHP_HOME/hyperf" && sha256sum -c --quiet "$here/upstream.sha256")
tmp=$(mktemp -d)
tables=()
cleanup(){
    for table in "${tables[@]}";do M3_LIGHT_TABLE="$table" "${php[@]}" reference.php drop; done
    rm -f "$tmp/lightdb"
    rmdir "$tmp"
}
trap cleanup EXIT
go version >"$out/go-version.txt"
go vet ./...
go build -race -o "$tmp/lightdb" .
export M3_LIGHT_TABLE="m3_light_$(python3 -c 'import secrets;print(secrets.token_hex(8))')"
"${php[@]}" reference.php test >"$out/php.json"
tables+=("$M3_LIGHT_TABLE")
"$tmp/lightdb" read >"$out/go-read-php.json"
export M3_LIGHT_TABLE="m3_light_$(python3 -c 'import secrets;print(secrets.token_hex(8))')"
"$tmp/lightdb" test >"$out/go.json"
tables+=("$M3_LIGHT_TABLE")
"${php[@]}" reference.php read >"$out/php-read-go.json"
python3 - "$out" <<'PY'
from pathlib import Path
import sys,json
out=Path(sys.argv[1])
def read(name):return json.loads((out/(name+'.json')).read_text())
p,g=read('php'),read('go')
if json.dumps(p,sort_keys=True)!=json.dumps(g,sort_keys=True):raise SystemExit("trace mismatch")
expected=[dict(id=1,note=None,amount="12345678901234.5600",label="committed"),dict(id=2,note="",amount="0.0000",label="empty")]
if not(p['rows']==expected==read('php-read-go')==read('go-read-php')):raise SystemExit("cross read mismatch")
if not(p['insert_id']==1 and p['inside']=='rollback' and p['initial']['note'] is None and p['affected']==1 and p['after_rollback'] is None and p['same_connection'] and p['missing'] is None):raise SystemExit("expected transaction state mismatch")
summary=dict(component="hyperf/db",transport="PDO MySQL",matched_fields=len(p),bidirectional_reads=2,ok=True)
(out/'summary.json').write_text(json.dumps(summary,indent=2)+'\n')
print(json.dumps(summary))
PY
