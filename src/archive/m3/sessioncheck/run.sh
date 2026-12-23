#!/usr/bin/env bash
set -euo pipefail
export HYPERF_PHP_HOME="${HYPERF_PHP_HOME:-/tmp/hfphp-app}"
out="${1:?provide a new JSON output path}"
[[ ! -e "$out" ]] || { echo 'Use a new output path' >&2; exit 2; }
[[ -x "$HYPERF_PHP_HOME/bin/php" && -r "$HYPERF_PHP_HOME/root/vendor/autoload.php" ]] || { echo 'Run bash php/setup.sh first' >&2; exit 2; }
target="$(cd -- "$(dirname -- "$out")" && pwd)/$(basename -- "$out")"
cd -- "$(dirname -- "$0")"
export GOWORK=off GOTOOLCHAIN=local GOPROXY=off
temp="$(mktemp)"
trap 'rm -f -- "$temp"' EXIT
go run -buildvcs=false -race . > "$temp"
set -C
cat "$temp" > "$target"
