#!/usr/bin/env bash
# Read the pinned PHP runtime, with a separate Composer project and proxy cache.
set -euo pipefail
cd "$(dirname "$0")/../../.."
: "${HYPERF_PHP_HOME:?provide an isolated Hyperf runtime}"
php="$HYPERF_PHP_HOME/bin/php"
project="$HYPERF_PHP_HOME/root"
[[ $HYPERF_PHP_HOME == /* && -x "$php" && -f "$project/vendor/autoload.php" ]]
tmp=$(mktemp -d)
tmp=$(cd "$tmp" && pwd -P)
trap 'rm -rf -- "$tmp"' EXIT
cp -R di/testdata/extensions/. "$tmp/"
cp "$project"/composer.{json,lock} "$tmp/"
ln -s "$project/vendor" "$tmp/vendor"
mkdir -p "$tmp/config/autoload" "$tmp/runtime"
cd "$tmp"
"$php" -d swoole.use_shortname=Off probe.php | tee result.log
grep -Fxq "M15 PHP parity passed" result.log
