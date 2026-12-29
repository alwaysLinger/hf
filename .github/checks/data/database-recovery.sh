#!/usr/bin/env bash
# Live runs require the disposable loopback fixtures defined in ci.yml.
set -euo pipefail
cd "$(dirname "$0")/../../.."
export GOWORK=off GOTOOLCHAIN=local GORACE=atexit_sleep_ms=0
unset M37_LIVE M37_SENTINEL M27_LIVE M27_CHILD_TABLE M10_EXIT_FIXTURE HF_MYSQL_DSN
tmp=$(mktemp -d)
trap 'rm -rf -- "$tmp"' EXIT
go version
case "${1:-core}" in
  core)
    tests=(TestM37PositionGuard TestM37CommitOutcomes TestM37InvalidationGuards)
    count=3 ;;
  live)
    export M37_LIVE=1 M3_DB_PORT=13306 M27_LIVE=1 M10_LIVE=1
    tests=(TestM37CommitReplyMySQL TestLiveConnectionRecovery TestM37InvalidationRecovery TestLiveInvalidations)
    count=1 ;;
  replica)
    bash .github/checks/data/data-boundaries.sh replica | tee "$tmp/replica"
    grep -Fq -- '--- PASS: TestLiveReplica/TestM37PositionSwitch (' "$tmp/replica"
    exit 0 ;;
  *) echo "usage: database-recovery.sh core|live|replica" >&2; exit 2 ;;
esac
pattern=$(IFS='|'; echo "${tests[*]}")
go test -race -count="$count" -mod=readonly -timeout=2m -v -run "^($pattern)$" \
  ./data ./database ./modelcache | tee "$tmp/go"
if [[ ${1:-core} == live ]]; then
  (cd labs/dialects && go test -race -count=1 -mod=readonly -timeout=2m -v \
    -run '^Test(M37InvalidationsPostgreSQL|InvalidationsPostgreSQL)$' .) | tee -a "$tmp/go"
  tests+=(TestM37InvalidationsPostgreSQL TestInvalidationsPostgreSQL)
fi
if grep -q -- '--- SKIP:' "$tmp/go"; then exit 1; fi
for test in "${tests[@]}"; do
  [[ $(grep -c "^--- PASS: $test (" "$tmp/go") == "$count" ]] || { echo "missing pass: $test" >&2; exit 1; }
done
echo "M37 ${1:-core}: ${#tests[@]} tests, $count rounds passed"
