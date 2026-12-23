#!/usr/bin/env bash
# Put Go 1.26.12 first on PATH. Existing source remains untouched.
set -euo pipefail
cd "$(dirname "$0")/.."
export GOWORK=off GOTOOLCHAIN=local GOPROXY=off GOFLAGS="-buildvcs=false -p=2"
t=$(mktemp -d)
trap 'rm -rf "$t"' EXIT
go version
test "$(go env GOVERSION)" = go1.26.12
cp -R core "$t/core"
cd "$t/core"
if go list -mod=readonly .; then echo 'expected 1.27 declaration to be rejected'; exit 1; fi
sed -i 's/^go 1\.27\.0$/go 1.26.0/' go.mod
cat go.mod
sha256sum zz_wire.go
go generate .
go run ./cmd/hfgen -check
sha256sum zz_wire.go
go vet ./...
go test -count=1 ./...
go run ./cmd/demo
