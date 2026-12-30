#!/usr/bin/env bash
set -euo pipefail
cd "$(dirname "$0")/../../.."
export GOWORK=off GOTOOLCHAIN=local GORACE=atexit_sleep_ms=0
unset M28_LIVE
case "${1:-core}" in
  core)
    python3 .github/checks/core/check-tests.py
    tests=(TestBudgetBounds TestSharedAdmission TestRetrySchedule TestWindowBreaker TestRetryInterruption
           TestDeadlineBeforeNotification TestDeadlineDuringBackoff
           TestRPCDeadlineBeforeTransport TestRPCDeadlineInFlight TestRPCDeadlineDuringObservation
           TestWeightedRandom TestRetryRouting TestRetryHistory TestNodeRecovery TestPoolFailover TestPoolRetryRouting TestPoolRefreshDuringRetry TestGroupRollback
           TestSnapshotAge TestSnapshotRefreshAge TestWatchSnapshotAge TestPoolSnapshotAge
           TestPoll TestConsulHTTPCheck TestNacosWatch TestNacosWatchCancellation
           TestRPCDrain TestHTTPDrain TestTCPDrain TestMultiplexDrain TestMultiplexCancellation TestMultiplexSequentialAtLimit
           TestPoolHalfOpen TestTypedPoolFailover TestTypedPoolProtocol TestTypedPoolAdmission)
    packages=(./cache ./web ./governance ./discovery ./rpc)
    ;;
  live)
    export M28_LIVE=1
    tests=(TestLiveSharedBudget)
    packages=(./web)
    ;;
  *) echo 'usage: governance.sh core|live' >&2; exit 2 ;;
esac
pattern=$(IFS='|'; echo "${tests[*]}")
go test -mod=readonly -race -count=1 -timeout=90s -json -run "^($pattern)$" "${packages[@]}" | \
  python3 -B .github/checks/core/support.py --verify-selected "${tests[@]}"
