#!/usr/bin/env bash
set -euo pipefail
cd "$(dirname "$0")/../../.."
export GOWORK=off GOTOOLCHAIN=local GORACE=atexit_sleep_ms=0
unset M22_LIVE M22_PHP M22_SWITCH HF_MYSQL_DSN
log=$(mktemp)
trap 'rm -f -- "$log"' EXIT
count=1
packages=(./orm)
case "${1:-core}" in
  core)
    files=(orm/{dirty,tracked,save,save_test,save_php_test}.go database/{position,position_test,replica_test}.go)
    gofmt -d "${files[@]}" | tee "$log"
    test ! -s "$log"
    tests=(M22SaveGuards PositionScope)
    packages+=(./database)
    count=3 ;;
  live)
    export M22_LIVE=1 M3_DB_PORT=13306
    tests=(M22SaveMySQL)
    count=3 ;;
  php)
    : "${HYPERF_PHP_HOME:?provide the isolated PHP runtime}"
    export M22_PHP=1 M3_DB_PORT=13306
    tests=(M22PartialPHP) ;;
  replica)
    python3 .github/checks/data/migrations-replica.py | tee "$log"
    grep -Fq 'M22 promotion: old position rejected' "$log"
    grep -q '^--- PASS: TestLiveReplica ' "$log"
    exit 0 ;;
  *) echo 'usage: bash .github/checks/data/data-boundaries.sh [core|live|php|replica]' >&2; exit 2 ;;
esac
pattern=$(IFS='|'; echo "${tests[*]}")
go test -race -mod=readonly -count="$count" -timeout=2m -v -run "^Test($pattern)$" "${packages[@]}" | tee "$log"
if grep -q -- '--- SKIP:' "$log"; then exit 1; fi
for test in "${tests[@]}"; do
  [[ $(grep -c "^--- PASS: Test$test " "$log") == "$count" ]]
done
echo "M22 ${1:-core} passed ($count rounds)"
