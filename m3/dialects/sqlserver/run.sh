#!/usr/bin/env bash
set -euo pipefail
export GOPROXY=off GOWORK=off GOTOOLCHAIN=local
out="${1:?usage: run.sh NEW_OUTPUT_DIRECTORY [--offline]}"
mkdir -- "$out"
out="$(cd -- "$out" && pwd)"
here="$(cd -- "$(dirname -- "$0")" && pwd)"
cd "$here"
case "${2:-}" in
    --offline) cp evidence/php.json "$out/php.json";;
    '')
        export HYPERF_PHP_HOME="${HYPERF_PHP_HOME:-/tmp/hfphp-app}"
        (cd "$HYPERF_PHP_HOME/hyperf" && sha256sum -c --quiet "$here/upstream.sha256")
        "$HYPERF_PHP_HOME/bin/php" -d swoole.use_shortname=Off -d display_errors=stderr reference.php >"$out/php.json"
        ;;
    *) echo "expected --offline or no flag" >&2; exit 2;;
esac
go version >"$out/go-version.txt"
go vet ./...
go test -race -count=3 ./... >"$out/tests.log"
go run . >"$out/go.json"
python3 - "$out" "${2:-}" <<'PY'
import json,sys
from pathlib import Path
out=Path(sys.argv[1])
php=json.loads((out/"php.json").read_text())
go=json.loads((out/"go.json").read_text())
expected=json.loads(Path("evidence/php.json").read_text())
def canonical(o):return json.dumps(o,sort_keys=True)
if len(go)!=7 or canonical(php)!=canonical(go) or canonical(php)!=canonical(expected):raise SystemExit('SQL Server grammar mismatch')
s={"php_origin":"recorded" if sys.argv[2] else "live","dialect":"sqlserver","grammar_only":True,"real_server":False,"identity_driver":"stub","select":5,"insert":2,"matched":7,"ok":True}
(out/"summary.json").write_text(json.dumps(s,indent=2)+"\n")
print(json.dumps(s))
PY
