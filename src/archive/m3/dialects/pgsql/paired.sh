#!/usr/bin/env bash
set -euo pipefail
php=( "$HYPERF_PHP_HOME/bin/php" -d swoole.use_shortname=Off -d display_errors=stderr reference.php )
"${php[@]}" probe >"$2/php.json"
"$1" probe >"$2/go.json"
"$1" read >"$2/php-to-go.json"
"${php[@]}" read >"$2/go-to-php.json"
