#!/usr/bin/env bash
# Rehearse generated applications with today's CLI and a reviewed earlier
# checkout. Both modules may have the same VERSION. Nothing is published.
set -euo pipefail
cd -P "$(dirname "$0")/../../.."
legacy=10de0a0dfe7514deb86b77adf61aee9f32fefea8
starter=8e0379e425c1a411c53c6b993849e15177df5672
if [[ $# != 1 || ${1:-} != /* ]]; then
    echo "usage: bash .github/checks/cli/check-app-compat.sh /absolute/checkout" >&2
    exit 2
fi
baseline=$(git -C "$1" --no-replace-objects rev-parse HEAD)
if [[ "$baseline" != "$legacy" && "$baseline" != "$starter" ]]; then
    echo "expected reviewed checkout $legacy or $starter" >&2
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

(cd "$work/baseline" && go build -mod=readonly -o "$work/previous-hf" ./cmd/hf)

# Keep the pre-hftest rejection below. For the newer baseline check old
# sources first, then upgrade only the runtime, never the user's templates.
if [[ "$baseline" == "$starter" ]]; then
    version=$(cat VERSION)
    "$work/stage" "$root" "$work/proxy" "$version"
    for preset in default minimal orders service cache queue schedule; do
        case $preset in
            default) flags=() ;;
            minimal|orders|service) flags=(--preset "$preset") ;;
            *) flags=(--with "$preset") ;;
        esac
        "$work/previous-hf" new "${flags[@]}" "$work/$preset" example.org/shop
        (
            cd "$work/$preset"
            "$hf" check .
            "$hf" upgrade --plan .
            go build -mod=readonly -o "$work/old" .
            export GOMODCACHE="$work/upgrade-cache" GONOSUMDB="$module"
            export GOPROXY="file://$work/proxy,file://$downloads"
            mv framework "$work/$preset-backup"
            go mod edit -dropreplace="$module" -require="$module@$version"
            go mod download "$module"
            # The bundled queue omits starter/tasks/schedule.go. The full
            # pinned package also compiles cron, so resolve its checksums
            # from the file proxies before the read-only generation checks.
            go list -mod=mod -deps -test ./... >/dev/null
            zip=$module/@v/$version.zip
            cmp "$work/proxy/$zip" "$GOMODCACHE/cache/download/$zip"
            go mod verify
            "$hf" generate .
            "$hf" check .
            [[ $(go list -m -f '{{if not .Replace}}{{.Version}}{{end}}' "$module") == "$version" ]]
            go test -race -mod=readonly -count=1 ./...
            go build -mod=readonly -o "$work/new" .
            case $preset in
                default|orders) command=(notify 42) ;;
                *) command=(app info) ;;
            esac
            HF_ORDER_DIR="$work/before" "$work/old" "${command[@]}" > "$work/result"
            HF_ORDER_DIR="$work/after" "$work/new" "${command[@]}" | cmp - "$work/result"
            echo "PASS upgraded $preset"
        )
    done
    exit 0
fi

# Run a generated application with a test-only consumer. On the older module
# only the original starter tests must be present and runnable.
check_app() (
    local name=$1 runtime=${2:-$hf}
    cd "$work/$name"
    local required=(TestSameAssembly)
    if [[ $name == minimal || $name == service ]]; then required=(TestApp); fi

    # Repeating generation must preserve user edits. A pre-Optional dependency
    # must reject the flag without upgrading or leaving a partial package.
    if [[ $name != previous* ]]; then
        local files=(go.mod)
        if [[ -f go.sum ]]; then files+=(go.sum); fi
        sha256sum "${files[@]}" > "$work/module"
        "$hf" make request --patch edit .
        sha256sum -c "$work/module"
        [[ ${#files[@]} == 2 || ! -e go.sum ]]
        [[ -f modules/request_edit/entry.go ]]
        echo '// local change' >> modules/request_edit/entry.go
    fi
    cp -R . "$work/before-$name"
    if "$hf" make request --patch edit . >"$work/rejected" 2>&1; then
        echo "$name: unexpected PATCH generation success" >&2
        exit 1
    fi
    diff -qr "$work/before-$name" .
    if [[ $name == previous* ]]; then
        grep -F 'web.Optional' "$work/rejected"
    fi

    if [[ $name != previous* ]]; then
        mkdir -p modules/app
        cp "$guide/patch.go" modules/app/
        cp "$guide/notify_test.go" .
        cat > patch_test.go <<'GO'
package main

import (
    "errors"
    "net/http"
    "net/http/httptest"
    "strings"
    "testing"

    "example.org/shop/modules/request_edit"
    "example.org/shop/wired"
    "github.com/hyperf/hf/hftest"
    "github.com/hyperf/hf/hftest/factory"
    "github.com/hyperf/hf/validation"
)

func TestGeneratedPatch(t *testing.T) {
    request := func(body string) *http.Request {
        r := httptest.NewRequestWithContext(t.Context(), "PATCH", "/edit", strings.NewReader(body))
        r.Header.Set("Content-Type", "application/json")
        return r
    }
    if _, err := request_edit.Bind(request("{}"), nil); !errors.Is(err, validation.ErrUnauthorized) {
        t.Fatal("missing authorization policy should deny access", err)
    }
    empty, err := request_edit.Bind(request("{}"), validation.Allow)
    if err != nil || empty != (request_edit.Input{}) {
        t.Fatal("omitted fields should remain absent", err)
    }
    got, err := request_edit.Bind(request(`{"enabled":false,"quota":0,"remark":null}`), validation.Allow)
    if err != nil { t.Fatal(err) }
    if v, ok := got.Enabled.Get(); !ok || v { t.Fatal("lost false") }
    if v, ok := got.Quota.Get(); !ok || v != 0 { t.Fatal("lost zero") }
    if v, ok := got.Remark.Get(); !ok || v != nil { t.Fatal("lost explicit null") }
    for _, body := range []string{`{"quota":null}`, `{"quota":"0"}`, `{"quota":1,"quota":2}`, `{"tenant":7}`} {
        if _, err := request_edit.Bind(request(body), validation.Allow); err == nil {
            t.Fatal("accepted invalid input", body)
        }
    }
}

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
        required+=(TestPatchConsumer TestNotify TestGeneratedPatch)
        # The new tests import transaction through factory. Resolve their additional
        # dependencies before switching back to read-only module checks.
        if [[ $name == current ]]; then go list -mod=mod -deps -test ./... > /dev/null; fi
    fi
    "$runtime" generate .
    "$runtime" check .
    if [[ $runtime == "$hf" ]]; then
        grep -Fq "$module/config/provider" wired/zz_hyperf.gen.go
        if grep -Fq "$module/provider" wired/zz_hyperf.gen.go; then exit 1; fi
    fi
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
    "$runtime" build .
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
    local name=$1 source=$2 version runtime=$hf
    version=$(cat "$source/VERSION")
    "$work/stage" "$source" "$work/$name-proxy" "$version"
    local zip=$module/@v/$version.zip
    python3 -B "$root/.github/checks/cli/check-module.py" --zip "$work/$name-proxy/$zip"
    export GOMODCACHE="$work/$name-cache" GONOSUMDB="$module"
    export GOPROXY="file://$work/$name-proxy,file://$downloads"
    if [[ $name == previous ]]; then
        # The original zip predates config/provider. Verify rejection on the
        # exact bytes and run that application with its matching CLI.
        if "$hf" new --json --require "$version" incompatible example.org/shop > "$work/error.json"; then
            echo "unexpected success with an incompatible runtime" >&2
            exit 1
        fi
        python3 - "$work/error.json" <<'CHECK'
import json, sys
with open(sys.argv[1]) as f:
    error = json.load(f)["error"]
assert error["code"] == "framework_incompatible" and "config/provider" in error["message"]
CHECK
        [[ ! -e incompatible && -z $(find . -maxdepth 1 -name '.hf-new-*' -print) ]]
        runtime=$work/previous-hf
    fi
    "$runtime" new --require "$version" "$name" example.org/shop
    [[ ! -e $name/framework ]]
    check_app "$name" "$runtime"
    cd "$name"
    [[ $(go list -mod=readonly -m -f '{{if not .Replace}}{{.Dir}}{{end}}' "$module") == "$GOMODCACHE/$module@$version" ]]
    cmp "$work/$name-proxy/$zip" "$GOMODCACHE/cache/download/$zip"
    go mod verify
    if [[ $name == previous* ]]; then
        [[ ! -e $GOMODCACHE/$module@$version/hftest && ! -e $GOMODCACHE/$module@$version/web/optional.go ]]
    fi
    echo "PASS $name $module@$version from isolated proxy"
)
check_pin current "$root"
check_pin previous "$work/baseline"

# Run today's CLI against the same limited surface after moving only the
# configuration package. Do not add hftest or web.Optional to this fixture.
cp -R "$work/baseline" "$work/migrated"
mv "$work/migrated/provider" "$work/migrated/config/provider"
check_pin previous-migrated "$work/migrated"
