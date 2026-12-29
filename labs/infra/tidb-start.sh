#!/usr/bin/env bash
set -euo pipefail
umask 077
cd "${1:?usage: bash tidb-start.sh LAB_DIR}"
base="$PWD/base/usr"
export LD_LIBRARY_PATH="$base/lib/x86_64-linux-gnu"
export PATH="$base/bin:$PATH"
[[ -f .m3-root && -x ./tidb-server ]] || exit 2
python3 - <<'PY'
import socket
s=socket.socket()
s.setsockopt(socket.SOL_SOCKET,socket.SO_REUSEADDR,1)
s.bind(('127.0.0.1',14000))
PY
mkdir -p tidb-tmp
if [[ ! -d tidb-data ]]; then
    printf "ALTER USER 'root'@'%%' IDENTIFIED BY '%s';\n" "$(python3 -c 'import secrets; print(secrets.token_hex(24))')" >tidb-init.sql
    cat >>tidb-init.sql <<'SQL'
CREATE DATABASE m3test CHARACTER SET utf8mb4 COLLATE utf8mb4_bin;
CREATE USER 'm3'@'127.0.0.1' IDENTIFIED BY 'm3test';
GRANT ALL ON m3test.* TO 'm3'@'127.0.0.1';
SQL
elif [[ ! -f .tidb-initialized ]];then
    echo 'Use a fresh directory after an interrupted initialization.' >&2
    exit 2
else
    touch tidb-init.sql
fi
TMPDIR="$PWD/tidb-tmp" GOMAXPROCS=2 ./tidb-server -store=unistore -host=127.0.0.1 -advertise-address=127.0.0.1 -report-status=false -status-host=127.0.0.1 -P=14000 -socket= -path="$PWD/tidb-data" -temp-dir="$PWD/tidb-tmp" -log-file="$PWD/tidb.log" -initialize-sql-file="$PWD/tidb-init.sql" -L=warn </dev/null >tidb.stdout 2>&1 &
echo $! >tidb.pid
for n in {1..200}; do
    if MYSQL_PWD=m3test mysql --no-defaults --protocol=tcp -h127.0.0.1 -P14000 -um3 m3test -N -e 'select version(),database(),current_user()' 2>tidb-connect.log; then
        rm -f tidb-init.sql
        touch .tidb-initialized
        exit 0
    fi
    if ! kill -0 "$(cat tidb.pid)" 2>/dev/null;then break;fi
    sleep .2
done
echo 'Check tidb-connect.log and tidb.log for details.' >&2
exit 3
