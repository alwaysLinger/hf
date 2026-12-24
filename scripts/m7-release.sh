#!/usr/bin/env bash
# Rehearse installation from a local module proxy. Nothing is published.
set -euo pipefail
cd "$(dirname "$0")/.."
work=$(mktemp -d)
cleanup() {
    chmod -R u+w "$work"
    rm -rf -- "$work"
}
trap cleanup EXIT
export GOWORK=off GOTOOLCHAIN=local GORACE=atexit_sleep_ms=0
unset HF_HTTP_ADDR HF_HTTP_MAX_JSON_BYTES HF_SHUTDOWN_GRACE HF_ORDER_DIR
module=github.com/huangdijia/hyperf-go
version=$(cat VERSION)
go version
go mod download golang.org/x/mod github.com/graphql-go/graphql
go run ./src/internal/modproxy . "$work/proxy" "$version"
echo "module zip passed x/mod validation"
# Only the local, synthetic version is exempt from public checksum lookup.
# The second file URL contains dependencies already verified by the Go tool.
export GOPROXY="file://$work/proxy,file://$(go env GOMODCACHE)/cache/download"
export GONOPROXY=none GONOSUMDB="$module" GOMODCACHE="$work/cache" GOBIN="$work/bin"
cd "$work"
go install -trimpath "$module/src/cmd/hf@$version"
hf=$GOBIN/hf
"$hf" version | grep -F "hf $version "
"$hf" new --require "$version" pinned example.org/pinned
cd pinned
[[ ! -e framework && -s go.sum ]]
! grep -q '^replace' go.mod || exit 1
"$hf" doctor . | grep -Fx "framework $module $version"
"$hf" make module catalog
"$hf" check .
[[ "$(go run -mod=readonly . catalog)" == catalog ]]
cp wired/manifest.json "$work/original"
if "$hf" make module notify >"$work/collision.log" 2>&1; then
    echo "duplicate command accepted" >&2
    exit 1
fi
grep -q "duplicate command" "$work/collision.log"
cmp "$work/original" wired/manifest.json
[[ ! -e modules/notify ]]
echo "module catalog dispatched; duplicate command rolled back"
cat > extension_test.go <<'GO'
package main

import (
    "context"
    "testing"
    "github.com/huangdijia/hyperf-go/src/graphql"
)

func TestOptionalExtension(t *testing.T) {
    l := graphql.NewLoader(t.Context(), 1, func(_ context.Context, ids []int) (map[int]string, error) {
        return map[int]string{ids[0]: "loaded"}, nil
    })
    if v, err := l.Load(1)(); err != nil || v != "loaded" { t.Fatal(v, err) }
}
GO
go list -mod=mod -deps -test ./... >/dev/null
go mod verify
go test -mod=readonly -race -count=1 ./...
go build -mod=readonly -trimpath -o "$work/consumer" .
[[ "$("$work/consumer" notify 42)" == "handled notify:42" ]]
echo "installed from local proxy; version pin, optional GraphQL and clean consumer passed"
previous=${HF_UPGRADE_SOURCE:-${HF_M6_SOURCE:-}}
if [[ -n $previous ]]; then
    [[ "$previous" = /* && -f "$previous/src/templates/go.mod.tmpl" ]]
    (cd "$previous"; go build -mod=readonly -o "$work/old-hf" ./src/cmd/hf)
    cd "$work"
    "$work/old-hf" new old example.org/old
    cd old
    "$hf" check .
    cp go.mod "$work/offline.mod"
    cp wired/manifest.json "$work/offline.json"
    go mod edit -dropreplace="$module" -require="$module@$version"
    go mod download "$module"
    "$hf" generate .
    go test -mod=readonly -race -count=1 ./...
    cp "$work/offline.mod" go.mod
    rm -f go.sum
    "$work/old-hf" generate .
    cmp wired/manifest.json "$work/offline.json"
    go test -mod=readonly -race -count=1 ./...
    echo "${HF_UPGRADE_FROM:-M6} offline -> current module -> ${HF_UPGRADE_FROM:-M6} offline: original manifest and tests restored"
fi
