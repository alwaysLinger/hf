#!/usr/bin/env bash
set -euo pipefail
cd "$(dirname "$0")"
export GOMAXPROCS="${GOMAXPROCS:-2}" GOTOOLCHAIN=local
export GOFLAGS="-buildvcs=false -p=2"
mkdir -p raw
go version >raw/go-version.txt
go env GOOS GOARCH CGO_ENABLED >>raw/go-version.txt
sha256sum -c ai/freeze.sha256 ai/original.sha256 ai/followup.sha256 > raw/provenance.log
(
 cd hyper
 for v in v1 v2;do
   (cd "$v" && go run ../cmd/bindgen -check && go generate . && go run ../cmd/bindgen -check)
 done
)
for name in std kit hyper gf kratos zero laravel;do
 echo "checking $name"
 (
 cd "$name"
 go mod verify
 go mod tidy -diff
 go vet ./v1 ./v2
 go test -timeout=60s -count=3 -v ./v1 ./v2
 ) > "raw/$name.log" 2>&1 || { tail -30 "raw/$name.log"; exit 1; }
 if [[ ${RACE:-1} == 1 ]]; then
   (cd "$name" && go test -timeout=90s -count=1 -race ./v1 ./v2) > "raw/$name.race" 2>&1 || { tail -25 "raw/$name.race"; exit 1; }
 fi
done
(cd common && go vet ./...)
(cd hyper && go vet ./cmd/...)
(cd kit && go vet ./bind)
python3 ai/run.py

