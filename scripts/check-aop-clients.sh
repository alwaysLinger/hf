#!/usr/bin/env bash
# Run identical client calls with and without weaving. SQLite and -race require cgo.
set -euo pipefail
root=$(cd -- "$(dirname -- "$0")/.." && pwd -P)
tmp=$(mktemp -d)
trap 'rm -rf -- "$tmp"' EXIT
export GOWORK=off GOTOOLCHAIN=local

go build -C "$root" -mod=readonly -o "$tmp/hf" ./src/cmd/hf
cp -R "$root/src/fixtures/aopclients/testdata" "$tmp/clients"
cd "$tmp/clients"
go mod edit -replace="github.com/hyperf/hf=$root"
flags=(-mod=readonly -count=1 -race -v .)
go test "${flags[@]}"
"$tmp/hf" test "${flags[@]}" -args -woven
go mod verify
