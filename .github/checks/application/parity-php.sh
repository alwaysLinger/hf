#!/usr/bin/env bash
# Fail closed if the reference is absent or a PHP comparison gets skipped.
set -euo pipefail
cd "$(dirname "$0")/../../.."
: "${HYPERF_PHP_HOME:?set to the absolute runtime directory created by php/runtime/setup.sh}"
home=$HYPERF_PHP_HOME
[[ "$home" = /* && -x "$home/bin/php" && -f "$home/root/vendor/autoload.php" ]]
cmp php/runtime/composer.lock "$home/root/composer.lock"
manifest="$PWD/snowflake/testdata/upstream.sha256"
(cd "$home/hyperf" && sha256sum -c --quiet "$manifest")
echo "5843010f4ca834ec5c1199319a3a8ad068be8ae77a18d930cf4d8fa625585a33  hyperf.tar.gz" | (cd "$home" && sha256sum -c -)
"$home/bin/php" -r '
$base = getenv("HYPERF_PHP_HOME");
require "$base/root/vendor/autoload.php";
foreach (["database", "di", "collection"] as $pkg) {
    $path = Composer\InstalledVersions::getInstallPath("hyperf/$pkg");
    if (!$path || realpath($path) !== realpath("$base/hyperf/src/$pkg")) {
        throw new RuntimeException("Unexpected package location for $pkg");
    }
}
printf("PHP %s / Swoole %s / Hyperf 3.2.9\n", PHP_VERSION, SWOOLE_VERSION);'
log=$(mktemp)
trap 'rm -f -- "$log"' EXIT
M19_PHP=1 bash .github/checks/application/parity-core.sh | tee "$log"
if grep -q -- '--- SKIP:' "$log"; then exit 1; fi
for mark in 'DI parity: 10 operations matched' 'AOP parity: 6 calls matched' \
  'ORM PHP parity steps=16 queries=7 predicates=336' \
  'validation parity: 42 cases, 37 matched, 5 intentional differences' \
  'collection parity: 8 inputs, 40 matched projections' 'snowflake parity: 8 vectors, 7 transitions'; do
  grep -Fq "$mark" "$log" || { echo "missing $mark" >&2; exit 1; }
done
echo 'M19 PHP differential checks passed'
