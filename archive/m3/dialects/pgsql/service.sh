#!/usr/bin/env bash
# Run one command inside one private, short-lived PostgreSQL cluster.
set -euo pipefail
umask 077
unset PGHOSTADDR PGSERVICE PGSERVICEFILE PGOPTIONS PGSSLCERT PGSSLKEY PGPASSFILE PGUSER PGDATABASE
home="$(cd "${M3_PG_HOME:-/tmp/m3-pg17}";pwd)"
bin="$home/usr/lib/postgresql/17/bin"
export LD_LIBRARY_PATH="$home/usr/lib/x86_64-linux-gnu"
lab=$(mktemp -d)
cleanup() {
 if [[ -f "$lab/data/postmaster.pid" ]];then
    "$bin/pg_ctl" -D "$lab/data" -m fast -w stop || return 1
 fi
 if [[ -f "$lab/server.log" && ! -f "$lab/ok" ]];then
    tail -n 10 "$lab/server.log" >&2
 fi
 rm -rf -- "$lab"
}
trap cleanup EXIT
export PGHOST=127.0.0.1 PGPORT=15432 PGUSER=labadmin PGDATABASE=postgres PGSSLMODE=disable PGPASSWORD=$(python3 -c 'import secrets;print(secrets.token_hex(24))')
printf '%s\n' "$PGPASSWORD" > "$lab/pw"
"$bin/initdb" -D "$lab/data" --encoding=UTF8 --locale=C -U labadmin --pwfile="$lab/pw" -A scram-sha-256 > "$lab/init.out"
echo "listen_addresses='127.0.0.1'
unix_socket_directories=''
port=15432
jit=off
timezone='UTC'
shared_buffers='24MB'
max_connections=12" >> "$lab/data/postgresql.conf"
"$bin/pg_ctl" -D "$lab/data" -l "$lab/server.log" -w start
"$bin/psql" -X -v ON_ERROR_STOP=1 -c 'SELECT version()'
"$@"
touch "$lab/ok"
