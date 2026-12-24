#!/usr/bin/env bash
# Three fresh registries on loopback. Each M5 fixture pins the archive digest.
set -euo pipefail
cd "$(dirname "$0")/.."
export GOWORK=off GOTOOLCHAIN=local GORACE=atexit_sleep_ms=0
unset M5_CONFIG_NACOS M5_CONFIG_APOLLO M5_CONFIG_ETCD M5_CONFIG_ZK HYPERF_PHP_HOME
work=$(mktemp -d)
trap 'rm -rf -- "$work"' EXIT
bash scripts/m5-config.sh | tee "$work/etcd"
grep -q 'etcd: A -> B -> pinned A -> C' "$work/etcd"
bash scripts/m5-discovery-nacos.sh go test -race -count=1 -v -timeout=60s ./src/configcenter \
  -run '^TestLive(Nacos|History)$' | tee "$work/nacos"
grep -q 'Nacos: A -> B -> pinned A -> C' "$work/nacos"
bash scripts/m5-config-apollo.sh | tee "$work/apollo"
grep -q 'Apollo: two namespaces, local pin and resume verified' "$work/apollo"
echo "M14 config centers passed"
