#!/usr/bin/env bash
# A prepared archive/m2/verify/php-runtime and a warm Go cache are required.
set -euo pipefail
cd -P "$(dirname "$0")/../../.."
home=${HYPERF_PHP_HOME:?set to the absolute PHP reference directory}
[[ $home = /* && -x $home/bin/php && -f $home/root/vendor/autoload.php ]]
unset PROBE_NO_PROVIDERS
fixture=$PWD/internal/acceptance/testdata/annotations/php
work=$(mktemp -d)
trap 'rm -rf -- "$work"' EXIT
cmp archive/m2/verify/php-runtime/composer.lock "$home/root/composer.lock"
cmp archive/m2/verify/php-runtime/composer.json "$home/root/composer.json"
(cd "$home" && echo '5843010f4ca834ec5c1199319a3a8ad068be8ae77a18d930cf4d8fa625585a33  hyperf.tar.gz' | sha256sum -c -)
tar xzf "$home/hyperf.tar.gz" -C "$work" hyperf-3.2.9/src
diff -qr "$work/hyperf-3.2.9/src" "$home/hyperf/src"
for package in di cache command event framework http-server retry; do
    [[ "$home/root/vendor/hyperf/$package" -ef "$home/hyperf/src/$package" ]]
done
"$home/bin/php" -r 'printf("PHP %s, Swoole %s, Hyperf v3.2.9\n", PHP_VERSION, SWOOLE_VERSION);'

probe() (
    cd "$work/$1"
    timeout 30 "$home/bin/php" -d swoole.use_shortname=Off probe.php > "$work/$2.json"
)
for project in registered unregistered; do
    mkdir -p "$work/$project/runtime"
    cp -R "$fixture"/{app,config,probe.php} "$home/root"/composer.{json,lock} "$work/$project/"
    ln -s "$home/root/vendor" "$work/$project/vendor"
done
probe registered enabled
probe registered repeated
cmp "$work/enabled.json" "$work/repeated.json"
PROBE_NO_PROVIDERS=1 probe unregistered no-providers
# Remove declarations in-place without purging the previous scan or proxy cache.
sed -i '/^[[:space:]]*#\[/d' "$work"/registered/app/*.php
probe registered removed
python3 -B - "$fixture/expected.json" "$work" <<'PY'
import json
from pathlib import Path
import sys

expected = json.loads(Path(sys.argv[1]).read_text())
work = Path(sys.argv[2])
if set(expected) != {'enabled', 'removed'}:
    raise SystemExit('expected both annotation controls')
expected['no-providers'] = dict(expected['enabled'])
expected['no-providers']['proxy_files'] = ['Probe_Orders.proxy.php', 'Probe_Reader.proxy.php']
for key in ['async-queue', 'circuit-breaker', 'rate-limit-counter']:
    expected['no-providers'][key] = expected['removed'][key]
for name, want in expected.items():
    got = json.loads((work / (name + '.json')).read_text())
    if json.dumps(got, sort_keys=True) != json.dumps(want, sort_keys=True):
        raise SystemExit(f'{name}: unexpected PHP output {got}')
    print(name, json.dumps(got))
PY

# Also compare shared inputs and traces directly against the Go implementation.
export GOWORK=off GOTOOLCHAIN=local GOFLAGS= GOPROXY=off GONOPROXY=none GORACE=atexit_sleep_ms=0
go version
M19_PHP=1 M20_PHP=1 go test -mod=readonly -race -count=1 -v \
    -run '^Test(M19DIAspectParity|M20RuleCalls)$' ./di ./weaving | tee "$work/results"
if grep -q -- '--- SKIP:' "$work/results"; then exit 1; fi
for marker in 'M19 DI parity:' 'M19 AOP parity:' 'M20 AOP PHP parity:'; do
    grep -Fq "$marker" "$work/results" || exit 1
done
