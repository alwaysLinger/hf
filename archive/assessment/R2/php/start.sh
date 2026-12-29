#!/usr/bin/env bash
set -euo pipefail
home="${HYPERF_PHP_HOME:-/tmp/hfphp-app}"
export PORT="${PORT:-19501}" DB_PATH="${DB_PATH:-$home/lead.sqlite}"
if [[ "$DB_PATH" != /* ]]; then export DB_PATH="$PWD/$DB_PATH"; fi
cd "$home/root"
"$home/bin/php" initialize.php
exec "$home/bin/php" -d swoole.use_shortname=Off bin/hyperf.php start
