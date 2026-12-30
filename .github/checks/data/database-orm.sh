#!/usr/bin/env bash
# Tests run against isolated loopback fixtures only. Never use an application DSN.
set -euo pipefail
cd "$(dirname "$0")/../../.."
unset M27_LIVE M27_CHILD_TABLE HF_MYSQL_DSN
export GOWORK=off GOTOOLCHAIN=local GORACE=atexit_sleep_ms=0
work=$(mktemp -d)
trap 'rm -rf -- "$work"' EXIT
case ${1:-core} in
    core)
        tests='CursorSQL|ChunkByID|OutboxDialect|ReverseDDL'
        lab='CursorSQLite|ChunkByIDSQLite'
        ;;
    live)
        export M27_LIVE=1 M3_DB_PORT=13306
        tests='LiveConnectionRecovery|LiveReverseMigration'
        lab='CursorSQLite|CursorMySQL|CursorPostgreSQL|InvalidationsPostgreSQL|ChunkByIDSQLite|ChunkByIDMySQL|ChunkByIDPostgreSQL'
        ;;
    queries)
        export M27_LIVE=1 M3_DB_PORT=13306
        tests='ChunkByID'
        lab='ChunkByIDSQLite|ChunkByIDMySQL|ChunkByIDPostgreSQL'
        ;;
    *) echo 'usage: bash .github/checks/data/database-orm.sh [core|live|queries]' >&2; exit 2 ;;
esac
packages=(./database)
if [[ ${1:-core} != queries ]]; then packages+=(./modelcache ./cmd/hf); fi
go test -mod=readonly -count=1 -race -v -run "^Test($tests)$" "${packages[@]}" | tee "$work/main"
(cd labs/dialects && go test -mod=readonly -count=1 -race -v -run "^Test($lab)$" .) | tee "$work/lab"
IFS='|' read -ra expected <<< "$tests|$lab"
for name in "${expected[@]}"; do
    test "$(cat "$work/main" "$work/lab" | grep -c "^--- PASS: Test$name ")" = 1
done
echo "M27 ${1:-core} passed: ${#expected[@]} tests"
