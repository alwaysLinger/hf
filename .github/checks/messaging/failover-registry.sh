#!/usr/bin/env bash
# Reuse the isolated, checksum-pinned M5 agents with random loopback ports.
set -euo pipefail
cd "$(dirname "$0")/../../.."
export GOWORK=off GOTOOLCHAIN=local GORACE=atexit_sleep_ms=0
unset M38_REGISTRY M5_DISCOVERY_CONSUL M5_DISCOVERY_NACOS
log=$(mktemp)
trap 'rm -f -- "$log"' EXIT
check() {
  if grep -q -- '--- SKIP:' "$log"; then exit 1; fi
  local count=$1 name
  shift
  for name in "$@"; do
    [[ $(grep -c "^--- PASS: $name " "$log") == "$count" ]] || {
      echo "Expected $count passes for $name" >&2
      exit 1
    }
  done
}
go version
case "${1:-core}" in
  core)
    go test -mod=readonly -race -count=3 -v -timeout=60s ./discovery \
      -run '^Test(M38GroupOwnership|GroupRollback)$' | tee "$log"
    check 3 TestM38GroupOwnership TestGroupRollback
    ;;
  live)
    for agent in consul nacos; do
      name="TestM38${agent^}Rollback"
      M38_REGISTRY="$agent" bash ".github/checks/services/registry-discovery-$agent.sh" \
        go test -mod=readonly -race -count=1 -v -timeout=60s ./discovery -run "^$name$" | tee "$log"
      check 1 "$name"
    done
    ;;
  *) echo 'usage: bash .github/checks/messaging/failover-registry.sh [core|live]' >&2; exit 2 ;;
esac
