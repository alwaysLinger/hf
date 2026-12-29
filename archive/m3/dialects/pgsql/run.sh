#!/usr/bin/env bash
set -euo pipefail
umask 077
mkdir -- "${1:?usage: bash run.sh NEW_OUTPUT_DIRECTORY}"
out=$(cd "$1";pwd)
cd "$(dirname "$0")"
export GOWORK=off GOTOOLCHAIN=local
export HYPERF_PHP_HOME="${HYPERF_PHP_HOME:-/tmp/hfphp-app}"
scratch=$(mktemp -d)
trap 'rm -rf -- "$scratch"' EXIT
go vet ./...
go build -buildvcs=false -o "$scratch/probe" .
bash service.sh bash paired.sh "$scratch/probe" "$out"
python3 compare.py "$out"
