#!/usr/bin/env bash
set -euo pipefail
test $# = 1 || { echo 'usage: bash run.sh NEW_OUTPUT_PATH'; exit 2; }
mkdir "$1"
out=$(cd "$1" && pwd)
cd "$(dirname "$0")"
export GOWORK=off GOTOOLCHAIN=local CGO_ENABLED=1
tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT
sha256sum -c freeze.sha256
(
 cd app
 go mod verify
 go build -mod=readonly -buildvcs=false -o "$tmp/probe" .
 go vet ./...
)
go build -buildvcs=false -o "$tmp/baseline" baseline.go
go vet baseline.go
mkdir -p "$out/raw"
go version -m "$tmp/probe" | sed '1s/^.*: go/go/' > "$out/raw/build.txt"
python3 -B verify.py "$out" "$tmp/probe" "$tmp/baseline"
python3 -B verify.py "$out"
