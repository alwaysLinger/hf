#!/usr/bin/env bash
# Fetch the exact remote revision in isolation and exercise a standalone application.
set -euo pipefail
root=$(cd "$(dirname "$0")/../../.." && pwd -P)
# Keep the module declared by the pinned commit. Fetch it from the renamed repository.
repo=github.com/hyperf/hf
module=$(python3 "$root/.github/checks/release/original.py" --module)
commit=427945e166552b2499e9e1eb25f88aced9f6989b
tag=v0.1.0-beta.1
case ${1:-revision} in
    revision) ref=$commit ;;
    tag) ref=$tag ;;
    *) echo "expected revision or tag" >&2; exit 2 ;;
esac
work=$(mktemp -d)
cleanup() {
    chmod -R u+w "$work"
    rm -rf -- "$work"
}
trap cleanup EXIT
cd "$work"
export GOWORK=off GOTOOLCHAIN=local GORACE=atexit_sleep_ms=0
export GOPATH="$work/go" GOMODCACHE="$work/cache" GOBIN="$work/bin"
export GOPRIVATE="$module" GONOPROXY="$module" GONOSUMDB="$module"
export GIT_TERMINAL_PROMPT=0
unset HF_HTTP_ADDR HF_HTTP_MAX_JSON_BYTES HF_SHUTDOWN_GRACE HF_ORDER_DIR
go version
# This mapping is process-local and does not modify the caller's Git configuration.
export GIT_CONFIG_COUNT=1 GIT_CONFIG_KEY_0="url.https://$repo.insteadOf"
export GIT_CONFIG_VALUE_0="https://$module"
# Scope the runner credential to this download. No credentials in Git URLs or files.
if [[ -n ${HF_RELEASE_READ_TOKEN:-} ]]; then
    auth=$(printf 'x-access-token:%s' "$HF_RELEASE_READ_TOKEN" | base64 -w0)
    echo "::add-mask::$auth"
    export GIT_CONFIG_COUNT=2 GIT_CONFIG_KEY_1="http.https://$repo.extraheader"
    export GIT_CONFIG_VALUE_1="AUTHORIZATION: basic $auth"
    unset HF_RELEASE_READ_TOKEN auth
fi
go mod download -json "$module@$ref" > source.json || {
    python3 -c 'import json; print(json.load(open("source.json")).get("Error", "download failed"))'
    exit 1
}
version=$(python3 - "$module" "$commit" "$ref" "$tag" <<'PY'
import json
from pathlib import Path
import sys
module, sha, ref, tag = sys.argv[1:]
m = json.loads(Path("source.json").read_text())
if m["Path"] != module or m["Origin"]["Hash"] != sha or m.get("Replace"):
    raise SystemExit("unexpected Git origin or replacement")
if ref == tag and m["Version"] != tag:
    raise SystemExit("expected exact tag")
if Path(m["Dir"], "VERSION").read_text().strip() != tag:
    raise SystemExit("unexpected candidate version")
print(m["Version"])
PY
)
[[ $(go list -m -f '{{.Version}}' "$module@$ref") == "$version" ]]
echo "Original remote $module $version commit=$commit"
go install -trimpath "$module/src/cmd/hf@$version"
unset GIT_CONFIG_COUNT GIT_CONFIG_KEY_0 GIT_CONFIG_VALUE_0 GIT_CONFIG_KEY_1 GIT_CONFIG_VALUE_1
hf=$GOBIN/hf
"$hf" version | grep -F "hf $version "
"$hf" new --require "$version" shop example.org/shop
cd shop
[[ ! -e framework && -s go.sum ]]
[[ $(go list -mod=readonly -m -f '{{.Version}} {{if .Replace}}replaced{{else}}direct{{end}}' "$module") == "$version direct" ]]
"$hf" doctor . | grep -Fx "framework $module $version"
"$hf" make module catalog
"$hf" check .
go mod verify
mkdir "$work/deploy"
export GOPROXY=off GONOPROXY=none
go test -mod=readonly -race -count=1 ./...
go build -mod=readonly -trimpath -o "$work/deploy/storefront" .
cd "$work/deploy"
[[ $(./storefront catalog) == catalog ]]
python3 "$root/.github/checks/cli/cli-demo.py"
echo "Original independent consumer passed for $ref ($version)"
