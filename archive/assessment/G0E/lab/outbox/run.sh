#!/usr/bin/env bash
set -euo pipefail
cd "$(dirname "$0")"
export GOWORK=off GOTOOLCHAIN=local CGO_ENABLED=1
tmp="$(mktemp -d)"
trap 'rm -rf -- "$tmp"' EXIT
go build -mod=readonly -buildvcs=false -o "$tmp/probe" .
go mod verify
go vet ./...
mkdir -p raw
go version -m "$tmp/probe" | sed '1s/^.*: go/go/' >raw/go-version.txt
python3 -B verify.py "$tmp/probe" >"$tmp/summary.json"
cp "$tmp/summary.json" summary.json
python3 -B verify.py | cmp - summary.json
cat summary.json
