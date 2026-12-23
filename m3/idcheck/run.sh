#!/usr/bin/env bash
set -euo pipefail
export GOWORK=off GOTOOLCHAIN=local GOPROXY=off
out="${1:?usage: run.sh NEW_OUTPUT_DIRECTORY [--offline]}"
mkdir -- "$out"
out="$(cd -- "$out" && pwd)"
here="$(cd -- "$(dirname -- "$0")" && pwd)"
cd "$here"
case "${2:-}" in
    --offline)
        cp evidence/php.json "$out/php.json"
        ;;
    '')
        export HYPERF_PHP_HOME="${HYPERF_PHP_HOME:-/tmp/hfphp-app}"
        php=("$HYPERF_PHP_HOME/bin/php" -d swoole.use_shortname=Off -d display_errors=stderr)
        ( cd "$HYPERF_PHP_HOME/hyperf" && sha256sum -c --quiet "$here/upstream.sha256" )
        timeout 10s "${php[@]}" reference.php >"$out/php.json"
        ;;
    *) echo "expected --offline or no flag" >&2; exit 2;;
esac
go version >"$out/go-version.txt"
go vet ./...
go test -race -count=3 ./... >"$out/tests.log"
go run ./cmd/probe "$out/php.json" >"$out/go.json"
if [[ "${2:-}" != --offline ]]; then
    timeout 10s "${php[@]}" reference.php "$out/go.json" >"$out/php-read-go.json"
    cmp "$out/php-read-go.json" "$out/php.json"
fi
if command -v node >/dev/null; then
    node wire.js "$out/go.json" >"$out/wire.json"
fi
python3 - "$out" <<'PY'
import json,sys
from pathlib import Path
out=Path(sys.argv[1])
php=json.loads((out/"php.json").read_text())
go=json.loads((out/"go.json").read_text())
expected=json.loads(Path("evidence/php.json").read_text())
def canonical(o):return json.dumps(o,sort_keys=True)
if canonical(php)!=canonical(go) or canonical(go)!=canonical(expected):
    raise SystemExit("Snowflake outputs differ")
if len(go["vectors"])!=8 or len(go["transitions"])!=7:
    raise SystemExit("Unexpected fixture count")
s={"php_origin":"live" if (out/"php-read-go.json").exists() else "recorded","fixed_vectors":len(go["vectors"]),"clock_checks":len(go["transitions"]),"go_read_php":True,"php_read_go":(out/"php-read-go.json").exists(),"js_checked":(out/"wire.json").exists(),"ok":True}
(out/"summary.json").write_text(json.dumps(s,indent=2)+"\n")
print(json.dumps(s))
PY
