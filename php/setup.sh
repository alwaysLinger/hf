#!/usr/bin/env bash
set -euo pipefail
here="$(cd -- "$(dirname -- "$0")" && pwd)"
export HYPERF_PHP_HOME="${HYPERF_PHP_HOME:-/tmp/hfphp-app}"
if [[ ! -e "$HYPERF_PHP_HOME" ]]; then
    bash "$here/../archive/m2/verify/php-runtime/setup.sh"
fi
bash "$here/run.sh" versions <<< '{}'
