#!/usr/bin/env bash
set -euo pipefail
here="$(cd -- "$(dirname -- "$0")" && pwd)"
export HYPERF_PHP_HOME="${HYPERF_PHP_HOME:-/tmp/hfphp-app}"
if [[ ! -x "$HYPERF_PHP_HOME/bin/php" || ! -r "$HYPERF_PHP_HOME/root/vendor/autoload.php" ]]; then
    echo 'First run bash php/setup.sh with a fresh HYPERF_PHP_HOME' >&2
    exit 2
fi
exec "$HYPERF_PHP_HOME/bin/php" -d swoole.use_shortname=Off -d display_errors=stderr "$here/reference.php" "$@"
