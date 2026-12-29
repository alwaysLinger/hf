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
broker="${M4_BROKER_BIN:-$tmp}/nsqd"
if [[ ! -x "$broker" ]]; then
    broker="$tmp/nsqd"
    curl -fsSL --retry 2 --max-time 180 --proto '=https' 'https://s3.amazonaws.com/bitly-downloads/nsq/nsq-1.3.0.linux-amd64.go1.21.5.tar.gz' -o "$tmp/pkg.tgz"
    echo 'eeeb62e003ca7c514b6cb6ef1bbe9d3754f14657ef276e3ebb54b5d57bd7988a  '"$tmp/pkg.tgz" | sha256sum -c --quiet -
    tar xzf "$tmp/pkg.tgz" -O 'nsq-1.3.0.linux-amd64.go1.21.5/bin/nsqd' > "$broker"
    chmod +x "$broker"
fi
echo '8f58d2e916e97c86933bf7465a8ed55cf619bd2020e5a8454220158e2e393154  '"$broker" | sha256sum -c --quiet -
broker=$(realpath "$broker")
cd "$here"
go vet -mod=readonly ./...
go build -mod=readonly -race -buildvcs=false -o "$tmp/client" .
mkdir "$tmp/runtime"
"$HYPERF_PHP_HOME/bin/php" -d swoole.use_shortname=Off -l client.php
python3 verify.py "$out" "$broker" "$tmp/client" "$tmp/runtime"
