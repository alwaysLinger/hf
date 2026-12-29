#!/usr/bin/env bash
# Isolated HTTP v1 Nacos. Accept a test command for other adapters.
set -euo pipefail
umask 077
cd "$(dirname "$0")/../../.."
export GOWORK=off GOTOOLCHAIN=local
tmp=$(mktemp -d)
pid=
finish() {
    if [[ -n "$pid" ]]; then
        kill -TERM "$pid" 2>/dev/null || true
        for i in {1..25}; do kill -0 "$pid" 2>/dev/null || break; sleep .1; done
        kill -KILL "$pid" 2>/dev/null || true
        wait "$pid" 2>/dev/null || true
    fi
    rm -rf -- "$tmp"
}
trap finish EXIT
trap 'exit 130' INT TERM
if [[ -z "${M5_NACOS_TGZ:-}" ]]; then
    M5_NACOS_TGZ="$tmp/nacos.tar.gz"
    curl -fsSL --retry 2 --max-time 180 --proto '=https' \
      https://github.com/alibaba/nacos/releases/download/1.4.7/nacos-server-1.4.7.tar.gz -o "$M5_NACOS_TGZ"
fi
echo "e8c3717039bb9c213978117a8823bffe707d17cb3f1ad6d86918c42176299d74  $M5_NACOS_TGZ" | sha256sum -c --quiet -
tar -xzf "$M5_NACOS_TGZ" -C "$tmp" nacos/conf nacos/target/nacos-server.jar
port=$(python3 -c "import socket;s=socket.socket();s.bind(('127.0.0.1',0));print(s.getsockname()[1])")
export M5_CONFIG_NACOS="http://127.0.0.1:$port"
export M5_DISCOVERY_NACOS="$M5_CONFIG_NACOS"
(
    cd "$tmp"
    exec java -Xms90m -Xmx340m -XX:ActiveProcessorCount=2 \
        --add-opens java.base/java.lang=ALL-UNNAMED --add-opens java.base/java.util=ALL-UNNAMED \
        --add-opens java.base/java.nio=ALL-UNNAMED -Dnacos.standalone=true -Dnacos.home="$tmp/nacos" \
        -Dnacos.inetutils.ip-address=127.0.0.1 -Dserver.address=127.0.0.1 -Dserver.port="$port" \
        -Duser.home="$tmp" -jar nacos/target/nacos-server.jar --spring.config.location="file:$tmp/nacos/conf/"
) > "$tmp/log" 2>&1 &
pid=$!
for i in {1..300}; do
    if ! kill -0 "$pid" 2>/dev/null; then break; fi
    if grep -q 'Nacos started successfully' "$tmp/log"; then
        echo 'Nacos 1.4.7 standalone (loopback, HTTP v1)'
        if (($#)); then "$@"
        else go test -race -count=1 -v -timeout=45s ./discovery -run '^TestLiveNacos$'
        fi
        exit 0
    fi
    sleep .2
done
tail -16 "$tmp/log" >&2
exit 1
