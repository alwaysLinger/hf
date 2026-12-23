#!/usr/bin/env bash
set -euo pipefail
here=$(cd "$(dirname "$0")";pwd)
out="${1:?bash scheduler/run.sh NEW_RESULTS_DIR}"
out=$(cd "$(dirname "$out")";pwd)/$(basename "$out")
cd "$here"
: "${HYPERF_PHP_HOME:?prepare PHP runtime}"
(cd "$HYPERF_PHP_HOME/hyperf" && sha256sum -c --quiet "$here/upstream.sha256")
export GOWORK=off GOTOOLCHAIN=local GOMAXPROCS=2 GOFLAGS="-buildvcs=false -p=2" GORACE=atexit_sleep_ms=0
tmp=$(mktemp -d)
trap 'rm -rf -- "$tmp"' EXIT
go vet ./...
go build -race -o "$tmp/schedule" .
python3 verify.py "$tmp/schedule" "$out"
go version > "$out/versions.txt"
"$HYPERF_PHP_HOME/bin/php" -r 'require getenv("HYPERF_PHP_HOME")."/root/vendor/autoload.php";echo "PHP ",PHP_VERSION," Swoole ",SWOOLE_VERSION," Carbon ",Composer\InstalledVersions::getPrettyVersion("nesbot/carbon"),PHP_EOL;' >> "$out/versions.txt"
python3 audit.py "$out"
