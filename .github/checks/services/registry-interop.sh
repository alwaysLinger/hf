#!/usr/bin/env bash
# Run one registry per invocation. A successful Consul check must never
# substitute for missing Nacos cases (or vice versa).
set -euo pipefail
cd "$(dirname "$0")/../../.."
export GOWORK=off GOTOOLCHAIN=local GORACE=atexit_sleep_ms=0
unset HF_CONSUL_INTEROP HF_NACOS_INTEROP M38_REGISTRY M5_DISCOVERY_PHP
case ${1:-} in
    consul)
        export HF_CONSUL_INTEROP=1
        tests=(TestLiveConsulHTTPCheck TestHyperfConsulClient TestHyperfConsulServer)
        packages=(./discovery ./rpc)
        ;;
    nacos)
        export HF_NACOS_INTEROP=1 M38_REGISTRY=nacos
        tests=(TestHyperfNacosClient TestHyperfNacosServer TestHyperfNacosRefresh TestHyperfNacosWeights TestM38NacosRollback)
        packages=(./discovery ./rpc)
        ;;
    *) echo 'usage: registry-interop.sh consul|nacos' >&2; exit 2 ;;
esac
log=$(mktemp)
trap 'rm -f -- "$log"' EXIT
pattern=$(IFS='|'; echo "${tests[*]}")
# Run packages serially so cleanup can verify each test's own registry view.
bash ".github/checks/services/registry-discovery-$1.sh" \
    go test -p 1 -mod=readonly -race -count=1 -timeout=150s -v "${packages[@]}" \
    -run "^($pattern)$" | tee "$log"
if grep -Eq '^[[:space:]]*--- SKIP:' "$log"; then
    echo 'unexpected skipped registry test' >&2
    exit 1
fi
for name in "${tests[@]}"; do
    if [[ $(grep -c "^--- PASS: $name " "$log") != 1 ]]; then
        echo "expected $name to pass once" >&2
        exit 1
    fi
done
