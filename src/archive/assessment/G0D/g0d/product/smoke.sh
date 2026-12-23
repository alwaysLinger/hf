#!/usr/bin/env bash
set -euo pipefail
cd "$(dirname "$0")"
tmp="$(mktemp -d)"
trap 'rm -rf -- "$tmp"' EXIT
if [[ $# == 1 ]]; then
 bin="$1"
else
 bin="$tmp/hfdiff"
 GOTOOLCHAIN=local GOWORK=off GOPROXY=off go build -trimpath -buildvcs=false -o "$bin" .
fi
check(){
 local want=$1 got=0
 shift
 "$bin" "$@" || got=$?
 if [[ $got != "$want" ]]; then echo "expected exit $want, got $got" >&2;exit 1;fi
}
check 0 http examples/{php,go-kit}.json
check 1 http --paths examples/{php,go-old}.json
check 1 rows --key tenant,id examples/keys-{want,standard}.json
check 0 rows --key tenant,id examples/keys-{want,encoded}.json
check 0 drain --key tenant,id examples/{pending,drained}.json
check 1 drain --key sku,revision examples/stock-{in,stuck}.json
check 0 drain --key sku,revision examples/stock-{in,ok}.json
check 2 rows --key unknown examples/keys-{want,encoded}.json
echo '8 smoke checks OK'
