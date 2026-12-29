#!/usr/bin/env bash
# Build from a pinned, unmodified framework. Apply instrumentation only to the external consumer.
set -euo pipefail
cd -P "$(dirname "$0")/.."
if [[ $# != 1 || $1 != /* || -e $1 || -L $1 ]]; then
  echo "usage: bash scripts/m53-build.sh NEW_ABSOLUTE_DIRECTORY" >&2
  exit 2
fi
out=$(realpath -m -- "$1")
[[ $out != "$PWD" && $out != "$PWD/"* ]]
work=$(mktemp -d)
trap 'chmod -R u+w "$work"; rm -rf -- "$work"' EXIT
export GOWORK=off GOTOOLCHAIN=local PYTHONDONTWRITEBYTECODE=1
base=7357e902725c60623302f331572db853fcec63f7
version=v0.1.0-m53.0
module=github.com/hyperf/hf
mkdir "$work/accepted"
git archive "$base" -- . ':(exclude)plans' | tar -x -C "$work/accepted"
(cd "$work/accepted" && go mod download && go run -mod=readonly ./src/internal/modproxy . "$work/proxy" "$version")
cp "$work/accepted/src/queue/partitions.go" "$work/"
cp src/fixtures/{m41/measure,m42/entry,m43/probe,m44/timeline,m45/observe,m46/connect,m47/socket,m51/handoff,m53/probe53}.go.tmpl "$work/"
for overlay in src/fixtures/{m43/instrument,m44/timeline,m45/observe,m46/connect,m47/socket,m47/profile,m51/handoff,m53/probe}.patch; do
  cp "$overlay" "$work/"
  patch --batch --forward --fuzz=0 -s -d "$work" -p0 <"$overlay"
done
sed -i 's|"github\.com/hyperf/hyperf-go/src/|"github.com/hyperf/hf/src/|g' "$work"/{entry,probe}.go.tmpl
export GOPROXY="file://$work/proxy,file://$(go env GOMODCACHE)/cache/download"
export GONOPROXY=none GONOSUMDB="$module" GOMODCACHE="$work/cache" GOBIN="$work/bin"
cd "$work"
go install -trimpath "$module/src/cmd/hf@$version"
hf=$GOBIN/hf
"$hf" new --preset minimal --require "$version" consumer example.org/recovery
cd consumer
mkdir modules/soak
for path in ../*.go.tmpl; do cp "$path" "modules/soak/$(basename "$path" .tmpl)"; done
go list -mod=mod -deps ./modules/... >/dev/null
go mod verify
"$hf" generate .
"$hf" check .
"$hf" build .
(cd dist && sha256sum -c SHA256SUMS)
mkdir -p "$out/detail/service"
mv dist/app "$out/detail/service/"
cp -R config "$out/detail/service/"
cd "$work"
python3 - "$out/detail" "$module" "$version" "$base" <<'PY'
import hashlib,json,subprocess,sys
from pathlib import Path
root, module, version, base = sys.argv[1:]
def digest(p):
    return hashlib.sha256(p.read_bytes()).hexdigest()
deploy = Path(root)/"service"
app = deploy/"app"
info = json.loads(subprocess.check_output(["go", "version", "-m", "-json", app]))
deps = {d["Path"]: d["Version"] for d in info["Deps"]}
if (info["Path"] != "example.org/recovery" or any("Replace" in d for d in info["Deps"])
        or deps.get(module) != version or deps.get("github.com/redis/go-redis/v9") != "v9.17.3"):
    raise SystemExit("unexpected deployment")
inputs = [Path("partitions.go"), *Path().glob("*.patch"), *Path().glob("*.go.tmpl")]
build = dict(candidate=base, redis="v9.17.3", go=info["GoVersion"], module=module, version=version,
             app_sha256=digest(app), sources={p.name: digest(p) for p in inputs},
             config_sha256={str(p.relative_to(deploy)): digest(p) for p in (deploy/"config").rglob("*") if p.is_file()})
(Path(root)/"build.json").write_text(json.dumps(build, indent=2, sort_keys=True)+"\n")
PY
cp -R "$out/detail" "$out/stock"
diff -qr "$out/detail" "$out/stock"
