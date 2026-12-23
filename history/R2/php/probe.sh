#!/usr/bin/env bash
set -euo pipefail
home="${HYPERF_PHP_HOME:-/tmp/hfphp-app}"
src="$(cd -- "$(dirname -- "$0")" && pwd)"
sandbox="$(mktemp -d "${TMPDIR:-/tmp}/hfphp-probe.XXXXXXXX")"
trap 'rm -rf -- "$sandbox"' EXIT
cd "$sandbox"
ln -s "$home/root/vendor" vendor
cp "$home/root"/composer.{json,lock} .
cp -R "$home/root/config" "$src/probes/app" .
cat >config/config.php <<'PHP'
<?php
return [
    'app_env' => 'dev',
    'scan_cacheable' => false,
    Hyperf\Contract\StdoutLoggerInterface::class => ['log_level' => ['warning', 'error', 'critical']],
];
PHP
export DB_PATH="$sandbox/example.sqlite"
"$home/bin/php" "$home/root/initialize.php"
"$home/bin/php" -d swoole.use_shortname=Off "$src/probes/check.php"
