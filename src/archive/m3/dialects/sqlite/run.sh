#!/usr/bin/env bash
set -euo pipefail
umask 077
out="${1:?usage: bash run.sh NEW_OUTPUT_FOLDER}"
mkdir -- "$out"
out=$(cd -- "$out"; pwd)
cd "$(dirname -- "$0")"
export GOWORK=off GOTOOLCHAIN=local CGO_ENABLED=1
export HYPERF_PHP_HOME="${HYPERF_PHP_HOME:-/tmp/hfphp-app}"
php=( "$HYPERF_PHP_HOME/bin/php" -d swoole.use_shortname=Off -d display_errors=stderr reference.php )
scratch=$(mktemp -d)
trap 'rm -rf -- "$scratch"' EXIT
go vet ./...
go build -buildvcs=false -o "$scratch/probe" .
"${php[@]}" probe "$scratch/php.db" >"$out/php.json"
"$scratch/probe" probe "$scratch/go.db" >"$out/go.json"
"$scratch/probe" read "$scratch/php.db" >"$out/php-to-go.json"
"${php[@]}" read "$scratch/go.db" >"$out/go-to-php.json"
python3 compare.py "$out"
