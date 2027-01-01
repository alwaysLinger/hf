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
        tests='CursorSQL|ChunkByID|ChunkByIDBoundary|GroupKeysSQL|RelationStatsErrors|OutboxDialect|ReverseDDL'
        lab='CarbonSQLite|CreateEventsSQLite|CursorSQLite|ChunkByIDSQLite|RelationStatsSQLite'
        ;;
    live)
        export M27_LIVE=1 M3_DB_PORT=13306
        tests='LiveConnectionRecovery|LiveReverseMigration'
        lab='CarbonSQLite|CarbonMySQL|CarbonPostgreSQL|CreateEventsSQLite|CreateEventsMySQL|CursorSQLite|CursorMySQL|CursorPostgreSQL|InvalidationsPostgreSQL|ChunkByIDSQLite|ChunkByIDMySQL|ChunkByIDPostgreSQL|RelationStatsSQLite|RelationStatsMySQL|RelationStatsPostgreSQL'
        ;;
    queries)
        export M27_LIVE=1 M3_DB_PORT=13306
        tests='ChunkByID|ChunkByIDBoundary|GroupKeysSQL|RelationStatsErrors'
        lab='CarbonSQLite|CarbonMySQL|CarbonPostgreSQL|ChunkByIDSQLite|ChunkByIDMySQL|ChunkByIDPostgreSQL|RelationStatsSQLite|RelationStatsMySQL|RelationStatsPostgreSQL'
        ;;
    *) echo 'usage: bash .github/checks/data/database-orm.sh [core|live|queries]' >&2; exit 2 ;;
esac
packages=(./database ./orm)
if [[ ${1:-core} != queries ]]; then packages+=(./modelcache ./cmd/hf); fi
go test -mod=readonly -count=1 -race -v -run "^Test($tests)$" "${packages[@]}" | tee "$work/main"
(cd labs/dialects && go test -mod=readonly -count=1 -race -v -run "^Test($lab)$" .) | tee "$work/lab"
IFS='|' read -ra expected <<< "$tests|$lab"
for name in "${expected[@]}"; do
    test "$(cat "$work/main" "$work/lab" | grep -c "^--- PASS: Test$name ")" = 1
done
echo "M27 ${1:-core} passed: ${#expected[@]} tests"
