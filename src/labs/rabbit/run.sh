#!/usr/bin/env bash
set -euo pipefail
umask 077
: "${M4_RABBIT_HOME:?set M4_RABBIT_HOME}"
: "${HYPERF_PHP_HOME:?set HYPERF_PHP_HOME}"
out="${1:?bash run.sh NEW_OUTPUT_DIRECTORY}"
mkdir -- "$out"
out="$(cd "$out" && pwd)"
cd "$(dirname -- "$0")"
here="$PWD"
export GOWORK=off GOTOOLCHAIN=local PYTHONDONTWRITEBYTECODE=1
(cd "$HYPERF_PHP_HOME/hyperf" && sha256sum -c --quiet "$here/upstream.sha256")
tmp="$(mktemp -d)"
trap 'rm -f -- "$tmp/worker"; rmdir "$tmp"' EXIT
go version > "$out/go-version.txt"
go vet ./...
go build -race -buildvcs=false -o "$tmp/worker" .
python3 verify.py "$tmp/worker" "$out"
