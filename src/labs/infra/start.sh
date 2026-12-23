#!/usr/bin/env bash
# Start the isolated Hyperf M3 lab under the private directory used by setup.sh.
set -euo pipefail
umask 077
cd "${1:?usage: bash start.sh LAB_DIR}"
base="$PWD/base/usr"
export LD_LIBRARY_PATH="$base/lib/x86_64-linux-gnu"
export PATH="$base/bin:$base/sbin:$PATH"
[[ -f .m3-root && -x "$base/sbin/mysqld" && -x "$base/bin/redis-server" ]] || exit 2
mkdir -p tmp
python3 - <<'PY'
import socket
sockets=[]
for port in (13306,16379):
    s=socket.socket()
    s.setsockopt(socket.SOL_SOCKET,socket.SO_REUSEADDR,1)
    s.bind(('127.0.0.1',port))
    sockets.append(s)
PY
options=(--no-defaults --basedir="$base" --lc-messages-dir="$base/share/mysql-8.4" --datadir="$PWD/mysql" --socket= --log-error="$PWD/mysqld.log" --secure-file-priv=NULL --pid-file="$PWD/mysqld.pid" --bind-address=127.0.0.1 --port=13306 --skip-name-resolve --mysqlx=OFF --skip-log-bin --innodb-buffer-pool-size=64M --innodb-redo-log-capacity=32M --max-connections=60 --tmpdir="$PWD/tmp" --default-time-zone=+00:00)
if [[ ! -d mysql ]];then
    mysqld "${options[@]}" --initialize-insecure
    printf "ALTER USER 'root'@'localhost' IDENTIFIED BY '%s';\n" "$(python3 -c 'import secrets; print(secrets.token_hex(24))')" >init.sql
    cat >>init.sql <<'SQL'
CREATE DATABASE m3test CHARACTER SET utf8mb4 COLLATE utf8mb4_bin;
CREATE USER 'm3'@'127.0.0.1' IDENTIFIED BY 'm3test';
GRANT ALL ON m3test.* TO 'm3'@'127.0.0.1';
SQL
    options+=(--init-file="$PWD/init.sql")
elif [[ ! -f .initialized ]];then
    echo "Previous setup interrupted. Use a fresh directory." >&2
    exit 3
fi
mysqld "${options[@]}" --daemonize
export MYSQL_PWD=m3test
mysql --no-defaults --protocol=tcp -h127.0.0.1 -P13306 -um3 m3test -N -e 'select version(),database(),current_user()'
touch .initialized
rm -f init.sql
redis-server --bind 127.0.0.1 --port 16379 --protected-mode yes --daemonize yes --dir "$PWD" --save '' --appendonly no --pidfile "$PWD/redis.pid" --logfile "$PWD/redis.log"
for n in {1..50}; do
    if [[ "$(redis-cli -h 127.0.0.1 -p 16379 ping 2>/dev/null)" == PONG ]]; then
        redis-cli -h 127.0.0.1 -p 16379 INFO SERVER | grep '^redis_version'
        exit 0
    fi
    sleep 0.1
done
exit 4
