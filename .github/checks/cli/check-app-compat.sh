#!/usr/bin/env bash
# Rehearse generated applications with today's CLI and a reviewed pre-hftest
# checkout. Both modules may have the same VERSION. Nothing is published.
set -euo pipefail
cd -P "$(dirname "$0")/../../.."
baseline=10de0a0dfe7514deb86b77adf61aee9f32fefea8
if [[ $# != 1 || ${1:-} != /* || $(git -C "$1" --no-replace-objects rev-parse HEAD) != "$baseline" ]]; then
    echo "usage: bash .github/checks/cli/check-app-compat.sh /absolute/checkout/at/$baseline" >&2
    exit 2
fi
export GOWORK=off GOTOOLCHAIN=local GOFLAGS= GORACE=atexit_sleep_ms=0
export GOPROXY=off GONOPROXY=none GOVCS='*:off'
unset HF_ENV HF_CONFIG_DIR HF_SECRETS_DIR HF_HTTP_ADDR HF_HTTP_MAX_JSON_BYTES HF_SHUTDOWN_GRACE HF_ORDER_DIR
for name in ${!HF_CFG__@}; do unset "$name"; done
work=$(mktemp -d)
trap 'chmod -R u+w "$work"; rm -rf -- "$work"' EXIT
root=$PWD
hf=$work/hf
module=github.com/hyperf/hf
guide=$root/internal/acceptance/testdata/guide
mkdir "$work/baseline"
git -C "$1" --no-replace-objects archive "$baseline" | tar -x -C "$work/baseline"
go version
go build -mod=readonly -o "$hf" ./cmd/hf
go build -mod=readonly -o "$work/stage" ./internal/modproxy
downloads=$(go env GOMODCACHE)/cache/download

# Run a generated application with a test-only consumer. On the older module
# only the original starter tests must be present and runnable.
check_app() (
    local name=$1
    cd "$work/$name"
    local required=(TestSameAssembly)
    if [[ $name == minimal || $name == service ]]; then required=(TestApp); fi
    if [[ $name != previous ]]; then
        mkdir -p modules/app
        cp "$guide/patch.go" modules/app/
        cp "$guide/notify_test.go" .
        cat > patch_test.go <<'GO'
package main

import (
    "testing"

    "example.org/shop/wired"
    "github.com/hyperf/hf/hftest"
    "github.com/hyperf/hf/hftest/factory"
)

func TestPatchConsumer(t *testing.T) {
    t.Setenv("HF_ORDER_DIR", t.TempDir())
    c := hftest.New(t, wired.Build)
    input := factory.New(func(quota uint64) map[string]uint64 {
        return map[string]uint64{"quota": quota}
    }).Make(0)
    rec, err := c.JSON(t.Context(), "PATCH", "/products/preview", input)
    if err != nil { t.Fatal(err) }
    hftest.AssertStatus(t, rec, 200)
    got, err := hftest.DecodeJSON[map[string]*uint64](rec)
    if n := got["quota"]; err != nil || n == nil || *n != 0 || len(got) != 1 {
        t.Fatal("lost explicit zero", got, err)
    }
}
GO
        required+=(TestPatchConsumer TestNotify)
        # The new tests import data through factory. Resolve their additional
        # dependencies before switching back to read-only module checks.
        if [[ $name == current ]]; then go list -mod=mod -deps -test ./... > /dev/null; fi
    fi
    "$hf" generate .
    "$hf" check .
    go list -mod=readonly -deps . > "$work/deps"
    if grep -F "$module/hftest" "$work/deps"; then
        echo "$name: production imports test helpers" >&2
        exit 1
    fi
    go test -mod=readonly -race -count=1 -v ./... | tee "$work/tests"
    if grep -q -- '--- SKIP:' "$work/tests"; then exit 1; fi
    for test in "${required[@]}"; do
        grep -q "^--- PASS: $test " "$work/tests" || { echo "$name: missing $test" >&2; exit 1; }
    done
    "$hf" build .
    (cd dist && sha256sum -c SHA256SUMS)
)

cd "$work"
for preset in orders minimal service; do
    "$hf" new --preset "$preset" "$preset" example.org/shop
    [[ $(cd "$preset" && go list -mod=readonly -m -f '{{with .Replace}}{{.Dir}}{{end}}' "$module") == "$work/$preset/framework" ]]
    check_app "$preset"
    echo "PASS offline $preset"
done

check_pin() (
    local name=$1 source=$2 version
    version=$(cat "$source/VERSION")
    "$work/stage" "$source" "$work/$name-proxy" "$version"
    local zip=$module/@v/$version.zip
    python3 -B "$root/.github/checks/cli/check-module.py" --zip "$work/$name-proxy/$zip"
    export GOMODCACHE="$work/$name-cache" GONOSUMDB="$module"
    export GOPROXY="file://$work/$name-proxy,file://$downloads"
    "$hf" new --require "$version" "$name" example.org/shop
    [[ ! -e $name/framework ]]
    check_app "$name"
    cd "$name"
    [[ $(go list -mod=readonly -m -f '{{if not .Replace}}{{.Dir}}{{end}}' "$module") == "$GOMODCACHE/$module@$version" ]]
    cmp "$work/$name-proxy/$zip" "$GOMODCACHE/cache/download/$zip"
    go mod verify
    if [[ $name == previous ]]; then
        [[ ! -e $GOMODCACHE/$module@$version/hftest && ! -e $GOMODCACHE/$module@$version/web/optional.go ]]
    fi
    echo "PASS $name $module@$version from isolated proxy"
)
check_pin current "$root"
check_pin previous "$work/baseline"
