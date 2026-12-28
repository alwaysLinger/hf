#!/usr/bin/env bash
# Build an independent consumer from the current source using a disposable file proxy.
set -euo pipefail
cd -P "$(dirname "$0")/.."
if [[ $# != 1 || $1 != /* || -e $1 || -L $1 ]]; then
  echo "usage: bash scripts/m41-build.sh NEW_ABSOLUTE_DIRECTORY" >&2
  exit 2
fi
out=$(realpath -m -- "$1")
[[ $out != "$PWD" && $out != "$PWD/"* ]]
work=$(mktemp -d)
cleanup() {
  chmod -R u+w "$work"
  rm -rf -- "$work"
}
trap cleanup EXIT
export GOWORK=off GOTOOLCHAIN=local
module=github.com/hyperf/hf
version=v0.1.0-m41.0
go version
go mod download
go run -mod=readonly ./src/internal/modproxy . "$work/proxy" "$version"
# Preserve the archived inputs. Record the hash of the actual import-rebased copy.
sed 's|"github\.com/hyperf/hyperf-go/src/|"github.com/hyperf/hf/src/|g' src/fixtures/m41/entry.go.tmpl >"$work/entry.go.tmpl"
cp src/fixtures/m41/measure.go.tmpl "$work/"
cp src/queue/partitions.go "$work/"
export GOPROXY="file://$work/proxy,file://$(go env GOMODCACHE)/cache/download"
export GONOPROXY=none GONOSUMDB="$module" GOMODCACHE="$work/cache" GOBIN="$work/bin"
cd "$work"
go install -trimpath "$module/src/cmd/hf@$version"
hf=$GOBIN/hf
"$hf" new --preset minimal --require "$version" consumer example.org/recovery
cd consumer
mkdir modules/soak
for name in entry measure; do cp "../$name.go.tmpl" "modules/soak/$name.go"; done
go list -mod=mod -deps ./modules/... >/dev/null
go mod verify
"$hf" generate .
"$hf" check .
"$hf" doctor . | grep -Fx "framework $module $version"
"$hf" build .
(cd dist && sha256sum -c SHA256SUMS)
mkdir -p "$out/service"
mv dist/app "$out/service/"
cp -R config "$out/service/"
cd "$work"
python3 - "$out" "$module" "$version" <<'PY'
from pathlib import Path
import hashlib, json, subprocess, sys
root, module, version = sys.argv[1:]
root = Path(root)
def digest(p):
    return hashlib.sha256(Path(p).read_bytes()).hexdigest()
deploy = root / "service"
app = deploy / "app"
info = json.loads(subprocess.check_output(["go", "version", "-m", "-json", app]))
deps = info["Deps"]
if (info["Path"] != "example.org/recovery" or any("Replace" in d for d in deps) or
        [d["Version"] for d in deps if d["Path"] == module] != [version]):
    raise SystemExit("unexpected deployment")
build = dict(go=info["GoVersion"], module=module, version=version, app_sha256=digest(app),
             config_sha256={str(p.relative_to(deploy)): digest(p) for p in (deploy/"config").rglob("*") if p.is_file()},
             sources={name: digest(name) for name in ("entry.go.tmpl", "measure.go.tmpl", "partitions.go")})
(root / "build.json").write_text(json.dumps(build, indent=2, sort_keys=True) + "\n")
PY
