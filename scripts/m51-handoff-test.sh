#!/usr/bin/env bash
# Exercise the same Go overlay as the application using only local sockets.
set -euo pipefail
cd -P "$(dirname "$0")/.."
export GOWORK=off GOTOOLCHAIN=local GORACE=atexit_sleep_ms=0
export M39_MYSQL_PORT=0 M39_REDIS_PORT=0 M47_PROBE=1 M47_PROFILE=stock
unset M44_TRACE M44_CALIBRATE M51_SOCKET M51_TEST_CHILD
work=$(mktemp -d)
trap 'rm -rf -- "$work"' EXIT
cp src/fixtures/{m41/measure,m42/entry,m43/probe,m44/timeline,m45/observe,m46/connect,m47/socket,m47/socket_test,m51/handoff,m51/handoff_test}.go.tmpl "$work/"
for overlay in src/fixtures/{m43/instrument,m44/timeline,m45/observe,m46/connect,m47/socket,m47/profile,m51/handoff}.patch; do
  patch --batch --forward --fuzz=0 -d "$work" -p0 <"$overlay"
done
sed -i 's|"github\.com/hyperf/hyperf-go/src/|"github.com/hyperf/hf/src/|g' "$work"/{entry,probe}.go.tmpl
for src in "$work"/*.go.tmpl; do mv "$src" "${src%.tmpl}"; done
run=(go test -race -mod=readonly -count=1 -timeout=60s -v)
"${run[@]}" -run '^TestM47' "$work"/*.go
export M51_SOCKET="$work/observer.sock"
for M47_PROFILE in detail stock; do
  "${run[@]}" -run '^TestM51' "$work"/*.go 2>&1 | tee "$work/log"
  grep -q '^--- PASS: TestM51Ownership (' "$work/log"
  grep -q '^--- PASS: TestM51ObserverFailure (' "$work/log"
  grep -q '^--- PASS: TestM51ObserverExit (' "$work/log"
  grep -q '^M51_ERROR open .*context canceled' "$work/log"
  [[ $(grep -c '^M51_ERROR open ' "$work/log") == 4 ]]
  [[ $(grep -c '^M51_ERROR close ' "$work/log") == 2 ]]
done
