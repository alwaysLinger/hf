#!/usr/bin/env bash
# Fail closed if the reference is absent or a PHP comparison gets skipped.
set -euo pipefail
cd "$(dirname "$0")/../../.."
: "${HYPERF_PHP_HOME:?set to the absolute runtime directory created by php/runtime/setup.sh}"
home=$HYPERF_PHP_HOME
[[ "$home" = /* && -x "$home/bin/php" && -f "$home/root/vendor/autoload.php" ]]
cmp php/runtime/composer.lock "$home/root/composer.lock"
echo "5843010f4ca834ec5c1199319a3a8ad068be8ae77a18d930cf4d8fa625585a33  hyperf.tar.gz" | (cd "$home" && sha256sum -c -)
"$home/bin/php" -r '
$base = getenv("HYPERF_PHP_HOME");
require "$base/root/vendor/autoload.php";
foreach (["config", "di", "context"] as $pkg) {
    $path = Composer\InstalledVersions::getInstallPath("hyperf/$pkg");
    if (!$path || realpath($path) !== realpath("$base/hyperf/src/$pkg")) {
        throw new RuntimeException("Unexpected package location for $pkg");
    }
}
printf("PHP %s / Swoole %s / Hyperf 3.2.9\n", PHP_VERSION, SWOOLE_VERSION);'
log=$(mktemp)
trap 'rm -f -- "$log"' EXIT
export M20_PHP=1
{ bash .github/checks/application/kernel-core.sh; bash .github/checks/application/kernel-demo.sh; } | tee "$log"
if grep -q -- '--- SKIP:' "$log"; then exit 1; fi
for mark in 'M20 AOP PHP parity: 7 calls matched' \
  'M20 PHP parity: merged config, 4 DI identities, 2 children and parent matched' \
  'M20 generated app: 17 HTTP 200, SIGTERM drained'; do
  grep -Fq "$mark" "$log" || { echo "missing $mark" >&2; exit 1; }
done
echo 'M20 PHP differential checks passed'
bash .github/checks/core/http-boundaries.sh php

bash .github/checks/data/data-boundaries.sh php

bash .github/checks/messaging/redis-boundaries.sh live
