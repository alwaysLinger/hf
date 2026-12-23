#!/usr/bin/env bash
# Runs against newly unpacked, local lab instances only. No truncation or reset.
set -euo pipefail
umask 077
cd "$(dirname "$0")/.."
: "${HYPERF_PHP_HOME:?export HYPERF_PHP_HOME}"
: "${M3_LAB:?export M3_LAB}"
: "${M3_PG_HOME:?export M3_PG_HOME}"
[[ "$M3_LAB" == /* && -f "$M3_LAB/.m3-root" && -x "$M3_LAB/tidb-server" && ! -e "$M3_LAB/mysql" && ! -e "$M3_LAB/tidb-data" ]] || { echo 'Expected a new lab from infra/setup.sh --tidb' >&2;exit 2; }
export GOWORK=off GOTOOLCHAIN=local PYTHONDONTWRITEBYTECODE=1
unset M3_DSN M3_DB_PORT M3_DB_NAME M3_DB_USER M3_DB_PASS M3_REDIS_PORT M3_INJECT M3_LIVE M3_POOL_TEST_DSN M3_REDIS_POOL_TEST
mkdir -- "${1:?Enter a new results directory}"
out=$(cd "$1" && pwd)
trap 'bash infra/stop.sh "$M3_LAB"' EXIT
bash infra/start.sh "$M3_LAB"
bash infra/tidb-start.sh "$M3_LAB"
bash run.sh "$out/core" --tidb
bash lightdb/run.sh "$out/lightdb"
bash ormcheck/run.sh "$out/orm"
bash sessioncheck/run.sh "$out/session.json"
bash idcheck/run.sh "$out/snowflake"
bash dialects/sqlite/run.sh "$out/sqlite"
bash dialects/pgsql/run.sh "$out/pgsql"
bash dialects/sqlserver/run.sh "$out/sqlserver"
echo "Live suite complete. See $out"
