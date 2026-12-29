#!/usr/bin/env bash
# Isolate the extra HTTP dependencies from the shared Hyperf runtime.
set -euo pipefail
umask 077
cd "$(dirname "$0")/../../.."
home=${HYPERF_PHP_HOME:?provide the runtime from archive/m2/verify/php-runtime/setup.sh}
if [[ $home != /* || ! -f "$home/root/vendor/autoload.php" ]]; then
    echo 'expected absolute HYPERF_PHP_HOME with root/vendor/autoload.php' >&2
    exit 1
fi
echo "d4674bd3c4b4d5a298daa55bb7c6670f7ec651f168a1d3887aaf502f492f7acc  $home/bin/php" | sha256sum -c -
echo "564e8ef1c09f08d3e3244b652e61379ee5153a8ea014debce0490ac9f81ec8de  $home/bin/composer.phar" | sha256sum -c -
cmp archive/m2/verify/php-runtime/composer.lock "$home/root/composer.lock"
python3 -B .github/checks/skills/check-components.py --upstream "$home/hyperf"

work=$(mktemp -d)
trap 'rm -rf -- "$work"' EXIT
cp rpc/testdata/consul/composer.{json,lock} "$work/"
export COMPOSER_HOME="$work/composer" HF_CONSUL_VENDOR="$work/vendor"
if [[ -n ${SSL_CERT_FILE:-} ]]; then export COMPOSER_CAFILE="$SSL_CERT_FILE"; fi
"$home/bin/php" "$home/bin/composer.phar" install --working-dir="$work" \
    --no-dev --prefer-dist --no-plugins --no-scripts --no-progress --no-interaction
"$home/bin/php" -r 'printf("PHP %s / Swoole %s\n", PHP_VERSION, SWOOLE_VERSION);'
go version
export HF_CONSUL_INTEROP=1 GORACE=atexit_sleep_ms=0
# Both directions use the same fresh agent, one after the other. Each checks
# the unfiltered registrations on exit, including unhealthy providers.
bash .github/checks/services/registry-discovery-consul.sh \
    go test -mod=readonly -race -count=1 -timeout=120s -v ./rpc \
    -run '^TestHyperfConsul(Client|Server)$' | tee "$work/log"
for name in TestHyperfConsulClient TestHyperfConsulServer; do
    if [[ $(grep -c "^--- PASS: $name " "$work/log") != 1 ]] || grep -Eq '^[[:space:]]*--- SKIP:' "$work/log"; then
        echo "expected $name to pass once with no skipped cases" >&2
        exit 1
    fi
done
