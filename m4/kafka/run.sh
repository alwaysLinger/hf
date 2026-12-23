#!/usr/bin/env bash
set -euo pipefail
umask 077
out="${1:?bash kafka/run.sh NEW_RESULTS_DIR}"
out=$(cd "$(dirname "$out")" && pwd)/$(basename "$out")
[[ ! -e "$out" ]] || exit 2
here=$(cd "$(dirname "$0")" && pwd)
cd "$here"
: "${HYPERF_PHP_HOME:?M4 Hyperf runtime directory}"
: "${M4_KAFKA_HOME:?run setup.sh first}"
export GOWORK=off GOTOOLCHAIN=local GOMAXPROCS=2 GORACE=atexit_sleep_ms=0
export GOFLAGS="-buildvcs=false -p=2" PYTHONDONTWRITEBYTECODE=1
(cd "$HYPERF_PHP_HOME/hyperf" && sha256sum -c --quiet "$here/upstream.sha256")
(cd "$M4_KAFKA_HOME" && sha256sum -c --quiet "$here/phpkafka.sha256")
scratch=$(mktemp -d)
trap 'rm -rf -- "$scratch"' EXIT
go mod verify
go vet ./...
go build -race -o "$scratch/probe" .
bash broker.sh python3 verify.py "$scratch/probe" "$out"
go version >"$out/versions.txt"
java -version 2>>"$out/versions.txt"
"$HYPERF_PHP_HOME/bin/php" -r 'echo "PHP ", PHP_VERSION, " Swoole ", SWOOLE_VERSION, PHP_EOL;' >>"$out/versions.txt"
python3 audit.py "$out"
