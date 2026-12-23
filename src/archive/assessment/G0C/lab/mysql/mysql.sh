#!/usr/bin/env bash
# Debian 13 amd64. All runtime files are isolated under G0C_MYSQL_HOME.
set -euo pipefail
umask 077
here=$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)
G0C_MYSQL_HOME=${G0C_MYSQL_HOME:-$here/../../../workg0c/mysql}
[[ $(id -u) != 0 ]] || { echo "Use a non-root account" >&2; exit 1; }
mkdir -p "$G0C_MYSQL_HOME"
home=$(cd "$G0C_MYSQL_HOME" && pwd)
[[ -O $home && $(stat -c '%a' "$home") = 700 ]] || { echo "Use your own mode-700 scratch directory" >&2; exit 1; }
export G0C_MYSQL_HOME="$home"
usr=$home/root/usr
export LD_LIBRARY_PATH=$usr/lib/x86_64-linux-gnu${LD_LIBRARY_PATH:+:$LD_LIBRARY_PATH}
export MYSQL_HISTFILE=/dev/null
unset MYSQL_PWD MYSQL_TCP_PORT MYSQL_UNIX_PORT
client=("$usr/bin/mysql" --defaults-file="$home/client.cnf" --no-login-paths --protocol=TCP -h127.0.0.1 -P33417 -ug0c --default-character-set=utf8mb4 g0c)
server=("$usr/sbin/mysqld" --no-defaults --basedir="$usr" --datadir="$home/data"
  --plugin-dir="$usr/lib/mysql/plugin" --lc-messages-dir="$usr/share/mysql-8.4"
  --tmpdir="$home/tmp" --socket= --pid-file="$home/mysqld.pid"
  --log-error="$home/mysql.log" --secure-file-priv=NULL --local-infile=OFF
  --mysqlx=OFF --bind-address=127.0.0.1 --port=33417 --skip-name-resolve
  --skip-log-bin --innodb-buffer-pool-size=64M --innodb-redo-log-capacity=32M)
case ${1:-} in
  fetch)
    cd "$home"
    while read -r sha path; do
      file=${path##*/}
      case $path in
        pool/mysql-*) base=https://repo.mysql.com/apt/debian ;;
        pool/main/*) base=https://deb.debian.org/debian ;;
        *) exit 1 ;;
      esac
      if [[ ! -f "$file" ]]; then
        curl --fail --show-error --silent --location --retry 2 --max-time 180 "$base/$path" -o "$file.part"
        mv "$file.part" "$file"
      fi
      echo "$sha  $file" | sha256sum --check -
      dpkg-deb --extract "$file" root
    done < "$here/packages.sha256"
    "$usr/sbin/mysqld" --no-defaults --version
    "$usr/bin/mysql" --no-defaults --version
    ;;
  run)
    shift
    (( $# > 0 )) || { echo "Provide a command to run with MySQL" >&2; exit 2; }
    exec 9>"$home/instance.lock"
    flock -n 9 || { echo "The scratch directory is busy" >&2; exit 1; }
    [[ -x $usr/sbin/mysqld && -x $usr/bin/mysql ]] || bash "$here/mysql.sh" fetch
    [[ ! -e "$home/mysqld.pid" ]] || { echo "Check the existing pid file" >&2; exit 1; }
    mkdir -p "$home/tmp"
    if [[ ! -d "$home/data" ]]; then
      admin=$(openssl rand -hex 24)
      printf '[client]\npassword=localtest\n' > "$home/client.cnf"
      cat > "$home/init.sql" <<SQL
ALTER USER 'root'@'localhost' IDENTIFIED BY '$admin' ACCOUNT LOCK;
CREATE DATABASE IF NOT EXISTS g0c CHARACTER SET utf8mb4 COLLATE utf8mb4_0900_ai_ci;
CREATE USER IF NOT EXISTS 'g0c'@'127.0.0.1' IDENTIFIED BY 'localtest';
GRANT ALL PRIVILEGES ON g0c.* TO 'g0c'@'127.0.0.1';
SQL
      unset admin
      "${server[@]}" --initialize-insecure --skip-networking
    fi
    if [[ -f "$home/init.sql" ]]; then
      server+=(--init-file="$home/init.sql")
    fi
    "${server[@]}" &
    dbpid=$!
    stop_database() {
      local rc=$?
      trap - EXIT INT TERM
      if kill -0 "$dbpid" 2>/dev/null; then
        kill -TERM "$dbpid" 2>/dev/null || true
        wait "$dbpid" || { echo "mysqld did not exit cleanly, see $home/mysql.log" >&2; exit 1; }
      elif (( rc == 0 )); then
        echo "mysqld exited early, see $home/mysql.log" >&2
        rc=1
      fi
      exit "$rc"
    }
    trap stop_database EXIT
    trap 'exit 130' INT
    trap 'exit 143' TERM
    ready=false
    for ((i=0; i<240; i++)); do
      kill -0 "$dbpid" 2>/dev/null || break
      if [[ -s $home/mysqld.pid && $(<"$home/mysqld.pid") = "$dbpid" ]] &&
         "${client[@]}" --connect-timeout=2 -e 'SELECT 1' >/dev/null 2>&1; then
        ready=true
        break
      fi
      sleep 0.25
    done
    if [[ $ready != true ]]; then
      echo "MySQL failed to become ready, see $home/mysql.log" >&2
      exit 1
    fi
    if [[ -f "$home/init.sql" ]]; then rm "$home/init.sql"; fi
    "$@" 9>&-
    ;;
  sql)
    shift
    exec "${client[@]}" "$@"
    ;;
  check)
    "${client[@]}" --batch --show-warnings -e '
      SELECT VERSION() AS version, @@version_comment AS distro, @@bind_address AS bind_address, @@port AS port, DATABASE() AS db, CURRENT_USER() AS account;
      SELECT @@transaction_isolation AS isolation_level, @@default_storage_engine AS storage_engine, @@log_bin AS log_bin, @@character_set_database AS charset, @@collation_database AS collation_name;
      SHOW GRANTS;'
    ;;
  *) echo "Usage: bash mysql.sh fetch|run COMMAND ...|check|sql [mysql args]" >&2; exit 2 ;;
esac
