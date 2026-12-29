#!/usr/bin/env bash
# Disposable Consul agent on random loopback ports.
set -euo pipefail
umask 077
cd "$(dirname "$0")/../../.."
export GOWORK=off GOTOOLCHAIN=local
tmp=$(mktemp -d)
pid=
finish() {
    if [[ -n "$pid" ]]; then
        kill -TERM "$pid" 2>/dev/null || true
        wait "$pid" || true
    fi
    rm -rf -- "$tmp"
}
trap finish EXIT
trap 'exit 130' INT TERM
if [[ -z "${M5_CONSUL_ZIP:-}" ]]; then
    M5_CONSUL_ZIP="$tmp/consul.zip"
    curl -fsSL --retry 2 --max-time 180 --proto '=https' \
      https://releases.hashicorp.com/consul/1.20.6/consul_1.20.6_linux_amd64.zip -o "$M5_CONSUL_ZIP"
fi
echo "37fc6f213a44c6db3a2b912966fb1415939e9b189ce1bc1eb07b7f87449a28c2  $M5_CONSUL_ZIP" | sha256sum -c --quiet -
unzip -qo "$M5_CONSUL_ZIP" consul -d "$tmp"
read -r http lan wan server < <(python3 - <<'PY'
import socket
pool=[socket.socket() for i in range(4)]
for s in pool: s.bind(("127.0.0.1",0))
print(*(s.getsockname()[1] for s in pool))
PY
)
export M5_DISCOVERY_CONSUL="http://127.0.0.1:$http"
"$tmp/consul" agent -dev -node=hf-m5 -advertise=127.0.0.1 -advertise-wan=127.0.0.1 -serf-lan-bind=127.0.0.1 -serf-wan-bind=127.0.0.1 -bind=127.0.0.1 -client=127.0.0.1 \
   -server-port="$server" -serf-lan-port="$lan" -serf-wan-port="$wan" -http-port="$http" \
   -grpc-port=-1 -grpc-tls-port=-1 -https-port=-1 -dns-port=-1 -hcl=disable_update_check=true \
   -data-dir="$tmp/data" > "$tmp/log" 2>&1 &
pid=$!
for i in {1..150}; do
    if ! kill -0 "$pid" 2>/dev/null; then break; fi
    if curl --noproxy '*' -fsS --max-time 1 "$M5_DISCOVERY_CONSUL/v1/status/leader" 2>/dev/null |
       grep -Fq "127.0.0.1:$server"; then
        echo 'Consul 1.20.6 standalone (loopback)'
        if (($#)); then "$@"
        else go test -race -count=1 -v -timeout=45s ./discovery -run '^TestLiveConsul$'
        fi
        exit 0
    fi
    sleep .1
done
tail -16 "$tmp/log" >&2
exit 1
