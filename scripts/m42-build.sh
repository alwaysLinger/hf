#!/usr/bin/env bash
# Build an independent consumer from the fixed M42 commit using a disposable file proxy.
set -euo pipefail
cd -P "$(dirname "$0")/.."
if [[ $# -lt 1 || $# -gt 2 || ( $# == 2 && ! $2 =~ ^(--baseline|--m43-old|--m43-new|--m43-local|--m44|--m45|--m46|--m47|--m48|--m49|--m51)$ ) || $1 != /* || -e $1 || -L $1 ]]; then
  echo "usage: bash scripts/m42-build.sh NEW_ABSOLUTE_DIRECTORY [--baseline|--m43-old|--m43-new|--m43-local|--m44|--m45|--m46|--m47|--m48|--m49|--m51]" >&2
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
module=github.com/hyperf/hyperf-go
version=v0.1.0-m42.0
go version
candidate=df357ce818b7b8d5dd9e5b176302b0c1b2c936b8
redis=v9.17.3
if [[ ${2:-} == --m51 ]]; then
  module=github.com/hyperf/hf
  candidate=2a705c3302e79f3d305be54c7dea1d2d983e3dbe
  version=v0.1.0-m51.0
elif [[ ${2:-} == --m49 ]]; then
  module=github.com/hyperf/hf
  candidate=09b2d8b8db6828e401c9d750ca99815506fd19df
  version=v0.1.0-m49.0
elif [[ ${2:-} == --m48 ]]; then
  module=github.com/hyperf/hf
  candidate=9145c0dbd9424ee285bd251b8c8c71e1839eff68
  version=v0.1.0-m48.0
elif [[ ${2:-} == --m47 ]]; then
  candidate=4e35ff074d1929ea9fba39fc8b03687b619650a2
  version=v0.1.0-m47.0
elif [[ ${2:-} == --m46 ]]; then
  candidate=64343d42ab6d39fda28ddfbb2ad718ade1e48906
  version=v0.1.0-m46.0
elif [[ ${2:-} == --m45 ]]; then
  candidate=339ebe819019cee9c9be518d11b87c1e6236a6e0
  version=v0.1.0-m45.0
elif [[ ${2:-} == --m44 ]]; then
  candidate=fb22606a9d00a9f6f50f6f23e05e1d0c37bd5803
  version=v0.1.0-m44.0
elif [[ ${2:-} == --m43-new || ${2:-} == --m43-local ]]; then
  candidate=2b3e2cd19e3fcaab91660e4b943ebb491d72ea48
  version=v0.1.0-m43.0
elif [[ ${2:-} == --baseline || ${2:-} == --m43-old ]]; then
  candidate=9408c9c7b08280c264d7ae1868792359a32c4dd1
  version=v0.1.0-m41.0
  redis=v9.17.2
fi
mkdir "$work/accepted"
git archive "$candidate" | tar -x -C "$work/accepted"
(cd "$work/accepted" && go mod download && go run -mod=readonly ./src/internal/modproxy . "$work/proxy" "$version")
cp src/fixtures/m42/entry.go.tmpl "$work/"
cp "$work/accepted/src/fixtures/m41/measure.go.tmpl" "$work/"
cp "$work/accepted/src/queue/partitions.go" "$work/"
sources=(entry.go.tmpl measure.go.tmpl partitions.go)
# Reuse the original overlays before adapting the isolated copy to the new module.
stage=${2:-}
if [[ $stage == --m48 || $stage == --m49 || $stage == --m51 ]]; then stage=--m47; fi
if [[ $stage == --m43-* || $stage == --m44 || $stage == --m45 || $stage == --m46 || $stage == --m47 ]]; then
  cp src/fixtures/m43/{probe.go.tmpl,instrument.patch} "$work/"
  patch --batch --forward --fuzz=0 -d "$work" -p0 <"$work/instrument.patch"
  sources+=(probe.go.tmpl instrument.patch)
  if [[ $stage == --m44 || $stage == --m45 || $stage == --m46 || $stage == --m47 ]]; then
    cp src/fixtures/m44/{timeline.go.tmpl,timeline.patch} "$work/"
    patch --batch --forward --fuzz=0 -d "$work" -p0 <"$work/timeline.patch"
    sources+=(timeline.go.tmpl timeline.patch)
    if [[ $stage == --m45 || $stage == --m46 || $stage == --m47 ]]; then
      cp src/fixtures/m45/{observe.go.tmpl,observe.patch} "$work/"
      patch --batch --forward --fuzz=0 -d "$work" -p0 <"$work/observe.patch"
      sources+=(observe.go.tmpl observe.patch)
      if [[ $stage == --m46 || $stage == --m47 ]]; then
        cp src/fixtures/m46/{connect.go.tmpl,connect.patch} "$work/"
        patch --batch --forward --fuzz=0 -d "$work" -p0 <"$work/connect.patch"
        sources+=(connect.go.tmpl connect.patch)
        if [[ $stage == --m47 ]]; then
          cp src/fixtures/m47/{socket.go.tmpl,socket.patch,profile.patch} "$work/"
          for overlay in socket profile; do
            patch --batch --forward --fuzz=0 -d "$work" -p0 <"$work/$overlay.patch"
          done
          sources+=(socket.go.tmpl socket.patch profile.patch)
        fi
      fi
    fi
  elif [[ $stage == --m43-local ]]; then
    cp src/fixtures/m43/transport.patch "$work/"
    patch --batch --forward --fuzz=0 -d "$work" -p0 <"$work/transport.patch"
    sources+=(transport.patch)
  fi
fi
if [[ ${2:-} == --m48 || ${2:-} == --m49 || ${2:-} == --m51 ]]; then
  sed -i 's|"github\.com/hyperf/hyperf-go/src/|"github.com/hyperf/hf/src/|g' "$work"/{entry,probe}.go.tmpl
fi
if [[ ${2:-} == --m51 ]]; then
  cp src/fixtures/m51/{handoff.go.tmpl,handoff.patch} "$work/"
  patch --batch --forward --fuzz=0 -d "$work" -p0 <"$work/handoff.patch"
  sources+=(handoff.go.tmpl handoff.patch)
fi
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
"$hf" doctor . | grep -Fx "framework $module $version"
"$hf" build .
(cd dist && sha256sum -c SHA256SUMS)
mkdir -p "$out/service"
mv dist/app "$out/service/"
cp -R config "$out/service/"
cd "$work"
python3 - "$out" "$module" "$version" "$candidate" "$redis" "${sources[@]}" <<'PY'
from pathlib import Path
import hashlib, json, subprocess, sys
root, module, version, candidate, expected, *sources = sys.argv[1:]
root = Path(root)
def digest(p):
    return hashlib.sha256(Path(p).read_bytes()).hexdigest()
deploy = root / "service"
app = deploy / "app"
info = json.loads(subprocess.check_output(["go", "version", "-m", "-json", app]))
deps = info["Deps"]
redis = [d["Version"] for d in deps if d["Path"] == "github.com/redis/go-redis/v9"]
if redis != [expected]:
    raise SystemExit("unexpected go-redis dependency")
print("M42 installed Redis dependency", redis[0])
if (info["Path"] != "example.org/recovery" or any("Replace" in d for d in deps) or
        [d["Version"] for d in deps if d["Path"] == module] != [version]):
    raise SystemExit("unexpected deployment")
build = dict(candidate=candidate, redis=redis[0], go=info["GoVersion"], module=module, version=version, app_sha256=digest(app),
             config_sha256={str(p.relative_to(deploy)): digest(p) for p in (deploy/"config").rglob("*") if p.is_file()},
             sources={name: digest(name) for name in sources})
(root / "build.json").write_text(json.dumps(build, indent=2, sort_keys=True) + "\n")
PY
