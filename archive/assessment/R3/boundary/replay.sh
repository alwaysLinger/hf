#!/usr/bin/env bash
set -euo pipefail
cd "$(dirname "$0")"
export GOFLAGS=-buildvcs=false
export CGO_ENABLED=1
go version
go mod verify
go vet .
echo 'vet of context fixture passed'
go tool contextcheck .
echo 'contextcheck of correct and wrong transaction contexts returned zero'
tmp=$(mktemp -d)
trap 'rm -rf -- "$tmp"' EXIT
if go tool contextcheck ./control >"$tmp/cc" 2>&1; then echo 'negative control was not caught';exit 1; fi
grep 'Non-inherited new context' "$tmp/cc" | sed 's|.*/control/control.go|control/control.go|'
if go build -tags negative ./badtype >"$tmp/bt" 2>&1;then echo 'wrong-type negative control did not fail';exit 1;fi
grep 'cannot use db' "$tmp/bt"
go test -count=10 -v .
go test -race -count=1 .
