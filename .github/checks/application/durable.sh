#!/usr/bin/env bash
# Only on a new, empty CI MySQL database and a disposable loopback Redis.
set -euo pipefail
cd -P "$(dirname "$0")/../../.."
root=$PWD
work=$(mktemp -d)
trap 'chmod -R u+w "$work"; rm -rf -- "$work"' EXIT
export GOWORK=off GOTOOLCHAIN=local GOFLAGS= GORACE=atexit_sleep_ms=0
unset DURABLE_PHASE DURABLE_STREAM
for var in ${!HF_@}; do unset "$var"; done
go build -mod=readonly -o "$work/hf" ./cmd/hf
module=github.com/hyperf/hf
version=$(cat VERSION)
go run -mod=readonly ./internal/modproxy "$root" "$work/proxy" "$version"
downloads=$(go env GOMODCACHE)/cache/download
export GOPROXY=off GONOPROXY=none GOVCS='*:off'
cd "$work"
exercise() (
    local mode=$1
    local flags=(--preset minimal --with database,queue)
    if [[ $mode == pinned ]]; then
        export GOMODCACHE="$work/cache" GONOSUMDB="$module"
        export GOPROXY="file://$work/proxy,file://$downloads"
        flags+=(--require "$version")
    fi
    "$work/hf" new "${flags[@]}" "$mode" example.org/shop
    cd "$mode"
    cp "$root"/.github/checks/application/testdata/durable/*_test.go .
    if [[ $mode == pinned ]]; then
        [[ ! -e framework ]]
        go list -mod=mod -deps -test ./... > /dev/null
        [[ $(go list -m -f '{{if not .Replace}}{{.Dir}}{{end}}' "$module") == "$GOMODCACHE/$module@$version" ]]
        cmp "$work/proxy/$module/@v/$version.zip" "$GOMODCACHE/cache/download/$module/@v/$version.zip"
        go mod verify
    else
        [[ $(go list -mod=readonly -m -f '{{with .Replace}}{{.Dir}}{{end}}' "$module") == "$PWD/framework" ]]
    fi
    "$work/hf" generate .
    "$work/hf" check .
    go test -mod=readonly -race -timeout=120s -count=1 -v ./... | tee "$work/results"
    if grep -q -- '--- SKIP:' "$work/results"; then exit 1; fi
    for test in TestApp TestOutboxRestart TestOutboxRecovery; do
        [[ $(grep -c "^--- PASS: $test " "$work/results") == 1 ]]
    done
    echo "Outbox consumer passed: $mode"
)
exercise offline
exercise pinned
