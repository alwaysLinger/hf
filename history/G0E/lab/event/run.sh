#!/usr/bin/env bash
set -euo pipefail
target="${1:?pass a new output directory}"
mkdir -- "$target"
target="$(cd -- "$target" && pwd)"
cd -- "$(dirname -- "$0")"
php_home="${HYPERF_PHP_HOME:-/tmp/hfphp-app}"
mkdir -- "$target/raw"
"$php_home/bin/php" probe.php "$php_home/root/vendor/autoload.php" > "$target/raw/hyperf.json"
GOWORK=off go run -mod=readonly . > "$target/raw/laravel.json"
python3 verify.py "$target/raw" > "$target/summary.json"
printf 'Verified records in %s\n' "$target"
