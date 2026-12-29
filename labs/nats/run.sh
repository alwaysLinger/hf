#!/usr/bin/env bash
set -euo pipefail
umask 077
out="${1:?usage: bash run.sh NEW_OUTPUT_DIRECTORY}"
mkdir -- "$out"
out=$(cd "$out" && pwd)
here=$(cd "$(dirname "$0")" && pwd)
export GOTOOLCHAIN=local GOWORK=off PYTHONDONTWRITEBYTECODE=1 GORACE=atexit_sleep_ms=0
export HYPERF_PHP_HOME="${HYPERF_PHP_HOME:-/tmp/hfphp-app}"
[[ -r $HYPERF_PHP_HOME/root/vendor/autoload.php && -x $HYPERF_PHP_HOME/bin/php ]]
(cd "$HYPERF_PHP_HOME/hyperf" && sha256sum -c --quiet "$here/upstream.sha256")
[[ "$(uname -sm)" == "Linux x86_64" ]]
tmp=$(mktemp -d)
trap 'rm -rf -- "$tmp"' EXIT
broker="${M4_BROKER_BIN:-$tmp}/nats-server"
if [[ ! -x "$broker" ]]; then
    broker="$tmp/nats-server"
    curl -fsSL --retry 2 --max-time 180 --proto '=https' 'https://github.com/nats-io/nats-server/releases/download/v2.11.8/nats-server-v2.11.8-linux-amd64.tar.gz' -o "$tmp/pkg.tgz"
    echo '397a6deffb5533e160de0cca322bc3dcaec7fb7282d66a3dfa87a9c183152ad1  '"$tmp/pkg.tgz" | sha256sum -c --quiet -
    tar xzf "$tmp/pkg.tgz" -O 'nats-server-v2.11.8-linux-amd64/nats-server' > "$broker"
    chmod +x "$broker"
fi
echo '07828a3ed0e251465ac06f756ec6e81d3f0813bf93c79e6c1c58387d5355f5c4  '"$broker" | sha256sum -c --quiet -
broker=$(realpath "$broker")
cd "$here"
go vet -mod=readonly ./...
go build -mod=readonly -race -buildvcs=false -o "$tmp/client" .
mkdir "$tmp/runtime"
"$HYPERF_PHP_HOME/bin/php" -d swoole.use_shortname=Off -l client.php
python3 verify.py "$out" "$broker" "$tmp/client" "$tmp/runtime"
