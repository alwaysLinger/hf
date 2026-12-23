#!/usr/bin/env bash
set -euo pipefail
cd "$(dirname "$0")"
unset CASE_FAIL TWICE VALIDATE
export GOTOOLCHAIN=local GOWORK=off GOFLAGS='-p=2 -buildvcs=false' GOMAXPROCS=2
scratch="$(mktemp -d)"
trap 'rm -rf -- "$scratch"' EXIT
export GOBIN="$scratch"
go install github.com/google/wire/cmd/wire@v0.7.0
go mod download
go mod verify
export GOPROXY=off
python3 -B run.py "$scratch"
python3 -B roles.py "$scratch"
