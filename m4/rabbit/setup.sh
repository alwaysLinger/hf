#!/usr/bin/env bash
set -euo pipefail
umask 077
: "${HYPERF_PHP_HOME:?set HYPERF_PHP_HOME to the installed PHP runtime}"
: "${M4_RABBIT_HOME:?set M4_RABBIT_HOME to a fresh absolute path}"
[[ "$(uname -sm)" == 'Linux x86_64' && "$M4_RABBIT_HOME" == /* && "${HYPERF_PHP_HOME}" == /* ]] || exit 2
here="$(cd -- "$(dirname -- "$0")";pwd)"
mkdir -- "$M4_RABBIT_HOME"
cd "$M4_RABBIT_HOME"
mkdir -p base pkg prof
python3 "$here/fetch.py" "$here/packages.sha256"
cp "$here/composer.json" "$here/composer.lock" prof/
cd prof
export COMPOSER_HOME="$M4_RABBIT_HOME/composer-home" PATH="$HYPERF_PHP_HOME/bin:$PATH"
php -d swoole.use_shortname=Off "$HYPERF_PHP_HOME/bin/composer.phar" install --no-dev --no-scripts --no-plugins --prefer-dist --no-interaction --no-progress
cd "$here"
GOWORK=off GOTOOLCHAIN=local go mod download
GOWORK=off GOTOOLCHAIN=local go mod verify
