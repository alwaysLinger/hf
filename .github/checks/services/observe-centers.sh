#!/usr/bin/env bash
# Three fresh registries on loopback. Each M5 fixture pins the archive digest.
set -euo pipefail
cd "$(dirname "$0")/../../.."
export GOWORK=off GOTOOLCHAIN=local GORACE=atexit_sleep_ms=0
unset M5_CONFIG_NACOS M5_CONFIG_APOLLO M5_CONFIG_ETCD M5_CONFIG_ZK HYPERF_PHP_HOME
work=$(mktemp -d)
trap 'rm -rf -- "$work"' EXIT
bash .github/checks/services/registry-config.sh | tee "$work/etcd"
grep -q 'etcd: A -> B -> pinned A -> C' "$work/etcd"
grep -q '^--- PASS: TestLiveEtcdMapping ' "$work/etcd"
bash .github/checks/services/registry-discovery-nacos.sh go test -race -count=1 -v -timeout=60s ./configcenter \
  -run '^TestLive(Nacos|History)$' | tee "$work/nacos"
grep -q 'Nacos: A -> B -> pinned A -> C' "$work/nacos"
grep -q '^[[:space:]]*--- PASS: TestLiveNacos/group ' "$work/nacos"
bash .github/checks/services/registry-config-apollo.sh | tee "$work/apollo"
grep -q 'Apollo: two namespaces, local pin and resume verified' "$work/apollo"
grep -q '^[[:space:]]*--- PASS: TestLiveApollo/group ' "$work/apollo"
grep -q '^[[:space:]]*--- PASS: TestLiveApollo/run ' "$work/apollo"
echo "M14 config centers passed"
