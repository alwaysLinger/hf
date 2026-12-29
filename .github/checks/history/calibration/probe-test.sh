#!/usr/bin/env bash
# Rebuild only the fixture in a disposable directory. No Redis or MySQL.
set -euo pipefail
cd -P "$(dirname "$0")/.."
export GOWORK=off GOTOOLCHAIN=local GORACE=atexit_sleep_ms=0 GOMAXPROCS=2
export M39_MYSQL_PORT=0 M39_REDIS_PORT=0 M47_PROBE=1 M47_PROFILE=stock
unset M44_TRACE M44_CALIBRATE M51_SOCKET M51_TEST_CHILD M53_PROBE_MODE
work=$(mktemp -d)
trap 'rm -rf -- "$work"' EXIT
cp src/fixtures/{m41/measure,m42/entry,m43/probe,m44/timeline,m45/observe,m46/connect,m47/socket,m47/socket_test,m51/handoff,m51/handoff_test,m53/probe53,m53/probe53_test}.go.tmpl "$work/"
for overlay in src/fixtures/{m43/instrument,m44/timeline,m45/observe,m46/connect,m47/socket,m47/profile,m51/handoff,m53/probe}.patch; do
  patch --batch --forward --fuzz=0 -s -d "$work" -p0 <"$overlay"
done
sed -i 's|"github\.com/hyperf/hyperf-go/src/|"github.com/hyperf/hf/src/|g' "$work"/{entry,probe}.go.tmpl
for src in "$work"/*.go.tmpl; do mv "$src" "${src%.tmpl}"; done
run_cases() {
  local name
  local IFS='|'
  "$work/check" -test.v -test.timeout=30s -test.run="^($*)$" 2>&1 | tee "$work/log"
  for name in "$@"; do
    grep -q "^--- PASS: $name (" "$work/log"
  done
}
case "${1:-test}" in
  test)
    go test -race -mod=readonly -c -o "$work/check" "$work"/*.go
    python3 -B scripts/m53-probe-clock.py "$work/check"
    for mode in baseline lock alloc encode handoff candidate; do
      export M53_PROBE_MODE="$mode"
      echo "M53 probe $mode"
      run_cases TestM47HeldReply TestM47Cancel TestM47Bounds TestM47DelayedReply TestM53Pending TestM53Format TestM53Selection
      M51_SOCKET="$work/test.sock" run_cases TestM51Ownership
    done
    M51_SOCKET="$work/test.sock" run_cases TestM51ObserverFailure TestM51ObserverExit
    ;;
  bench)
    go test -mod=readonly -c -o "$work/check" "$work"/*.go
    go version
    for mode in baseline baseline lock baseline alloc baseline encode baseline handoff baseline candidate baseline; do
      echo "M53 probe $mode"
      M53_PROBE_MODE="$mode" "$work/check" -test.run='^$' -test.bench='^BenchmarkM53' -test.benchmem -test.benchtime=150ms
    done
    ;;
  *) echo "usage: bash scripts/m53-probe-test.sh [test|bench]" >&2; exit 2 ;;
esac
