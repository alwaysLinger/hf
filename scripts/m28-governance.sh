#!/usr/bin/env bash
set -euo pipefail
cd "$(dirname "$0")/.."
export GOWORK=off GOTOOLCHAIN=local GORACE=atexit_sleep_ms=0
unset M28_LIVE
case "${1:-core}" in
  core)
    python3 scripts/m28-records.py
    tests=(TestBudgetBounds TestSharedAdmission TestRetrySchedule TestWindowBreaker
           TestWeightedRandom TestNodeRecovery TestPoolFailover TestGroupRollback)
    packages=(./src/cache ./src/web ./src/governance ./src/discovery ./src/rpc)
    ;;
  live)
    export M28_LIVE=1
    tests=(TestLiveSharedBudget)
    packages=(./src/web)
    ;;
  *) echo 'usage: m28-governance.sh core|live' >&2; exit 2 ;;
esac
log=$(mktemp)
trap 'rm -f "$log"' EXIT
pattern=$(IFS='|'; echo "${tests[*]}")
go test -mod=readonly -race -count=1 -timeout=90s -v -run "^($pattern)$" "${packages[@]}" | tee "$log"
for name in "${tests[@]}"; do
  grep -qF -- "--- PASS: $name (" "$log" || { echo "missing pass: $name" >&2; exit 1; }
done
