#!/usr/bin/env bash
# Prepare three deployable trees. The two versions exist only in this local proxy.
set -euo pipefail
cd -P "$(dirname "$0")/.."
root=$PWD
if [[ $# -lt 1 || $# -gt 2 || $1 != /* || ( $# == 2 && $2 != --m40 ) ]]; then
  echo 'usage: bash scripts/m39-build.sh ABSOLUTE_EMPTY_DIRECTORY [--m40]' >&2
  exit 2
fi
out=$(realpath -m -- "$1")
if [[ $out == "$root" || $out == "$root/"* || ( -e $out && ! -d $out ) ]]; then
  echo 'choose a directory outside the checkout' >&2
  exit 2
fi
mkdir -p "$out"
[[ -z $(find "$out" -mindepth 1 -print -quit) ]] || { echo 'output must be empty' >&2; exit 2; }
work=$(mktemp -d "$out/.build.XXXXXXXX")
cleanup() {
  chmod -R u+w "$work"
  rm -rf -- "$work"
}
trap cleanup EXIT
export GOWORK=off GOTOOLCHAIN=local
unset HF_ENV HF_CONFIG_DIR HF_SECRETS_DIR HF_HTTP_ADDR HF_HTTP_MAX_JSON_BYTES HF_SHUTDOWN_GRACE
for name in ${!HF_CFG__@}; do unset "$name"; done
module=github.com/hyperf/hyperf-go
old=0714b463d6e965b4cebd34e6e2189683d83bcd96
current=618fea93c2964af1e8b54e949a3fee97d09c15dd
before=v0.1.0-m37.0
after=v0.1.0-m38.0
if [[ $# == 2 ]]; then
  old=$current
  before=$after
  current=140a59e3ff5b4873545dd1a9c2a8114d8796bdb0
  after=v0.1.0-m39.0
fi
go version
git merge-base --is-ancestor "$old" "$current"
git merge-base --is-ancestor "$current" HEAD
go build -mod=readonly -o "$work/modproxy" ./src/internal/modproxy
stage_module() {
  local rev=$1 version=$2
  mkdir "$work/$rev"
  git archive "$rev" | tar -x -C "$work/$rev"
  "$work/modproxy" "$work/$rev" "$work/proxy" "$version"
  # Prime the dependency proxy from each revision's verified go.mod and go.sum.
  (cd "$work/$rev" && go mod download)
}
stage_module "$old" "$before"
stage_module "$current" "$after"
printf '%s\n' "$before" "$after" > "$work/proxy/$module/@v/list"
cp src/fixtures/m39/entry.go.tmpl "$work/entry.go.tmpl"

# Only the synthetic framework bypasses the public checksum database.
# Each CLI installs in its own empty module cache, with no direct VCS fallback.
deps=$(go env GOMODCACHE)
export GOPROXY="file://$work/proxy,file://$deps/cache/download" GONOPROXY=none GONOSUMDB="$module"
cd "$work"
for version in "$before" "$after"; do
  export GOMODCACHE="$work/cache-$version" GOBIN="$work/bin-$version"
  go install -trimpath "$module/src/cmd/hf@$version"
  "$GOBIN/hf" version | grep -F "hf $version "
done
export GOMODCACHE="$work/cache-$before"
"$work/bin-$before/hf" new --require "$before" --preset minimal consumer example.org/soak
cd consumer
mkdir modules/soak
cp "$work/entry.go.tmpl" modules/soak/entry.go
go list -mod=mod -deps ./modules/... >/dev/null
build_stage() {
  local stage=$1 version=$2 hf="$work/bin-$2/hf"
  export GOMODCACHE="$work/cache-$version"
  [[ ! -e framework && -s go.sum && "$(go list -mod=readonly -m -f '{{.Version}}' "$module")" == "$version" ]]
  go mod verify
  "$hf" generate .
  "$hf" check .
  "$hf" doctor . | grep -Fx "framework $module $version"
  "$hf" build .
  (cd dist && sha256sum -c SHA256SUMS)
  mkdir "$work/$stage"
  mv dist/app "$work/$stage/app"
  cp -R config "$work/$stage/"
  rm dist/SHA256SUMS
  rmdir dist
  cp go.mod go.sum wired/manifest.json "$work/$stage-inputs/"
}
mkdir "$work"/{old,current,rollback}-inputs
build_stage old "$before"
cp -R . "$work/original"
go mod edit -require="$module@$after"
GOMODCACHE="$work/cache-$after" go mod download "$module"
build_stage current "$after"
cp "$work/original"/go.{mod,sum} .
build_stage rollback "$before"
diff -qr "$work/original" .
cd "$work"
python3 - "$module" "$old" "$before" "$current" "$after" <<'PY'
import hashlib, json, pathlib, subprocess, sys

module, old, before, current, after = sys.argv[1:]
go = subprocess.check_output(["go", "env", "GOVERSION"], text=True).strip()

def sha(path):
    return hashlib.sha256(pathlib.Path(path).read_bytes()).hexdigest()

stages = {}
for name, commit, version in (("old", old, before), ("current", current, after), ("rollback", old, before)):
    path = pathlib.Path(name)
    app = path / "app"
    info = json.loads(subprocess.check_output(["go", "version", "-m", "-json", app]))
    deps = info["Deps"]
    if (info["GoVersion"] != go or info["Path"] != "example.org/soak" or
            any(d.get("Replace") for d in deps) or
            [d["Version"] for d in deps if d["Path"] == module] != [version]):
        raise SystemExit(f"unexpected build info for {name}")
    inputs = pathlib.Path(name + "-inputs")
    config = {str(f.relative_to(path)): sha(f) for f in sorted((path / "config").rglob("*")) if f.is_file()}
    stages[name] = dict(commit=commit, version=version, app_sha256=sha(app),
                        hf_sha256=sha(f"bin-{version}/hf"), config_sha256=config,
                        go_mod_sha256=sha(inputs / "go.mod"), go_sum_sha256=sha(inputs / "go.sum"),
                        manifest_sha256=sha(inputs / "manifest.json"))
if stages["old"] != stages["rollback"] or stages["current"]["config_sha256"] != stages["old"]["config_sha256"]:
    raise SystemExit("rollback or runtime configuration mismatch")
build = dict(go=go, module=module, application="example.org/soak", fixture_sha256=sha("entry.go.tmpl"), stages=stages)
pathlib.Path("build.json").write_text(json.dumps(build, indent=2, sort_keys=True) + "\n")
PY
mv build.json old current rollback "$out/"
