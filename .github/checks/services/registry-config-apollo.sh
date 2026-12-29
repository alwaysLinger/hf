#!/usr/bin/env bash
# Real Apollo Config Service, isolated H2 DB in MySQL compatibility mode.
set -euo pipefail
umask 077
cd "$(dirname "$0")/../../.."
export GOWORK=off GOTOOLCHAIN=local GORACE=atexit_sleep_ms=0
tmp=$(mktemp -d)
pid=
finish() {
    if [[ -n "$pid" ]]; then
        kill -TERM "$pid" 2>/dev/null || true
        wait "$pid" 2>/dev/null || true
    fi
    rm -rf -- "$tmp"
}
trap finish EXIT
trap 'exit 130' INT TERM
if [[ -z "${M5_APOLLO_ZIP:-}" ]]; then
    M5_APOLLO_ZIP="$tmp/config.zip"
    curl --proto '=https' -fsSL --retry 2 --max-time 240 \
      https://github.com/apolloconfig/apollo/releases/download/v2.4.0/apollo-configservice-2.4.0-github.zip -o "$M5_APOLLO_ZIP"
fi
if [[ -z "${M5_APOLLO_SQL:-}" ]]; then
    M5_APOLLO_SQL="$tmp/h2.sql"
    curl --proto '=https' -fsSL --retry 2 --max-time 60 \
      https://raw.githubusercontent.com/apolloconfig/apollo/v2.4.0/scripts/sql/profiles/h2-default/apolloconfigdb.sql -o "$M5_APOLLO_SQL"
fi
echo "b61ca1707f949c9adb2c0f6511bc428844b48a3839d29e299687669510b8e073  $M5_APOLLO_ZIP" | sha256sum -c --quiet -
echo "b0fd4d180c04860899fcdeadd461aa250ec8b527feef6ea66b8276babba2380b  $M5_APOLLO_SQL" | sha256sum -c --quiet -
unzip -p "$M5_APOLLO_ZIP" apollo-configservice-2.4.0.jar >"$tmp/cfg.jar"
# MySQL mode already defines UNIX_TIMESTAMP. All other upstream DDL is unchanged.
sed '/^CREATE ALIAS IF NOT EXISTS UNIX_TIMESTAMP /d' "$M5_APOLLO_SQL" >"$tmp/database.sql"
cat >>"$tmp/database.sql" <<'SQL'

INSERT INTO `App` (`AppId`, `Name`) VALUES ('SampleApp', 'M5');
INSERT INTO `AppNamespace` (`Name`, `AppId`) VALUES ('application', 'SampleApp');
INSERT INTO `Cluster` (`Name`, `AppId`) VALUES ('default', 'SampleApp');
INSERT INTO `Namespace` (`AppId`, `ClusterName`, `NamespaceName`) VALUES ('SampleApp', 'default', 'application');
INSERT INTO `Release` (`ReleaseKey`,`AppId`,`ClusterName`,`NamespaceName`,`Configurations`)
 VALUES ('m5-1','SampleApp','default','application','{"timeout":"100"}');
INSERT INTO `ReleaseMessage` (`Message`) VALUES ('SampleApp+default+application');
-- A second initial release for the history test, isolated from the M5 namespace.
INSERT INTO `AppNamespace` (`Name`, `AppId`) VALUES ('previous', 'SampleApp');
INSERT INTO `Namespace` (`AppId`, `ClusterName`, `NamespaceName`) VALUES ('SampleApp', 'default', 'previous');
INSERT INTO `Release` (`ReleaseKey`,`AppId`,`ClusterName`,`NamespaceName`,`Configurations`)
 VALUES ('previous-1','SampleApp','default','previous','{"timeout":"50"}');
INSERT INTO `ReleaseMessage` (`Message`) VALUES ('SampleApp+default+previous');
SQL
port=$(python3 -c 'import socket;s=socket.socket();s.bind(("127.0.0.1",0));print(s.getsockname()[1])')
export M5_CONFIG_APOLLO="http://127.0.0.1:$port"
(
    cd "$tmp"
    exec java -XX:ActiveProcessorCount=2 -Xms96m -Xmx340m -Duser.home="$PWD" \
      -Dserver.address=127.0.0.1 -Dserver.port="$port" -Dlogging.file.name="$PWD/apollo.log" \
      -Dspring.profiles.active=github,database-discovery -Dspring.profiles.group.github=mysql \
      '-Dspring.datasource.url=jdbc:h2:mem:m5;MODE=MySQL;DB_CLOSE_DELAY=-1;DB_CLOSE_ON_EXIT=FALSE;NON_KEYWORDS=VALUE,KEY;IGNORECASE=TRUE;CASE_INSENSITIVE_IDENTIFIERS=TRUE' \
      -Dspring.datasource.driver-class-name=org.h2.Driver -Dspring.datasource.username=sa -Dspring.datasource.password= \
      -Dspring.sql.init.mode=always -Dspring.sql.init.schema-locations=file:./database.sql \
      -Dspring.h2.console.enabled=false -Dspring.jpa.hibernate.ddl-auto=none -jar cfg.jar
) > "$tmp/log" 2>&1 &
pid=$!
for i in {1..300}; do
    if ! kill -0 "$pid" 2>/dev/null; then break; fi
    if grep -q 'Started ConfigServiceApplication' "$tmp/log"; then
        echo 'Apollo Config Service 2.4.0, H2 in MySQL compatibility mode'
        go test -race -count=1 -v -timeout=45s ./configcenter -run '^TestLive(Apollo|History)$'
        exit
    fi
    sleep .2
done
tail -20 "$tmp/log" >&2
exit 1
