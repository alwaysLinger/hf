#!/usr/bin/env bash
# Use the same application overlays against controlled loopback responses.
set -euo pipefail
cd -P "$(dirname "$0")/.."
export GOWORK=off GOTOOLCHAIN=local GORACE=atexit_sleep_ms=0
export M39_MYSQL_PORT=0 M39_REDIS_PORT=0 M47_PROBE=1 M47_PROFILE=stock
unset M44_TRACE M44_CALIBRATE
work=$(mktemp -d)
trap 'rm -rf -- "$work"' EXIT
cp src/fixtures/{m41/measure,m42/entry,m43/probe,m44/timeline,m45/observe,m46/connect,m47/socket,m47/socket_test}.go.tmpl "$work/"
for overlay in src/fixtures/{m43/instrument,m44/timeline,m45/observe,m46/connect,m47/socket,m47/profile}.patch; do
  patch --batch --forward --fuzz=0 -d "$work" -p0 <"$overlay"
done
# Pinned workloads retain their original imports. Only rebase the local test copies.
sed -i 's|"github\.com/hyperf/hyperf-go/src/|"github.com/hyperf/hf/src/|g' "$work"/{entry,probe}.go.tmpl
for src in "$work"/*.go.tmpl; do mv "$src" "${src%.tmpl}"; done
go test -race -mod=readonly -count=1 -timeout=60s -v "$work"/*.go | tee "$work/log"
for name in HeldReply DelayedReply Cancel Bounds; do
  [[ $(grep -c "^--- PASS: TestM47$name (" "$work/log") == 1 ]]
done
