#!/usr/bin/env bash
set -euo pipefail
output="${1:?please supply a new output directory}"
mkdir -- "$output"
output="$(cd -- "$output" && pwd)"
cd -- "$(dirname -- "$0")"
home="${HYPERF_PHP_HOME:-/tmp/hfphp-app}"
[[ "$home" == /* ]]
cmp "$home/root/composer.lock" ../event/php-runtime/composer.lock
temp="$(mktemp -d)"
trap 'rm -rf -- "$temp"' EXIT
for mode in plain woven; do
    project="$temp/$mode"
    mkdir -p "$project/app" "$project/config/autoload" "$project/runtime"
    cp "$home/root"/composer.{json,lock} "$project/"
    ln -s "$home/root/vendor" "$project/vendor"
    cp src/annotations.php "$project/config/autoload/"
    cp src/Target.php "$project/app/"
    cp src/probe.php "$project/"
    if [[ "$mode" == woven ]]; then
        cp src/StepAspect.php "$project/app/"
    fi
    (cd "$project" && "$home/bin/php" -d swoole.use_shortname=Off probe.php "$output/generated.php") > "$output/$mode.json"
done
python3 verify.py "$output" > "$output/summary.json"
