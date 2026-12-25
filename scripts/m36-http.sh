#!/usr/bin/env bash
# Repeated race checks and a separate, capacity-limited Linux filesystem.
set -euo pipefail
cd "$(dirname "$0")/.."
export GOWORK=off GOTOOLCHAIN=local GORACE=atexit_sleep_ms=0
unset M36_UPLOAD_TMPFS
tmp=$(mktemp -d)
image=""
cleanup() {
  if [[ -n "$image" ]]; then docker image rm "$image" >/dev/null; fi
  rm -rf -- "$tmp"
}
trap cleanup EXIT
go version
case "${1:-core}" in
  core)
    python3 scripts/m36-records.py --offline
    go test -mod=readonly -race -count=3 -v -timeout=2m -run '^TestM36' ./src/web ./src/kernel | tee "$tmp/log"
    tests=(UploadDiskFull Delegate Delegate/{short-circuit,once,twice,second-error,concurrent}
           ShutdownHTTP ShutdownHTTP/{drain,timeout})
    ;;
  tmpfs)
    # Import only the static test binary. No base image, host directory or network.
    CGO_ENABLED=0 go test -mod=readonly -c -o "$tmp/web.test" ./src/web
    image=$(tar -C "$tmp" -cf - web.test | docker import -)
    docker run --rm --network none --read-only --tmpfs /tmp:size=1m --tmpfs /uploads:size=64k \
      -e M36_UPLOAD_TMPFS=/uploads "$image" /web.test -test.run '^TestM36UploadDiskFull$' \
      -test.v -test.count=3 -test.timeout=1m | tee "$tmp/log"
    [[ $(grep -cF 'kernel ENOSPC writing to isolated upload directory' "$tmp/log") == 3 ]]
    tests=(UploadDiskFull)
    ;;
  *) echo 'usage: m36-http.sh core|tmpfs' >&2; exit 2 ;;
esac
if grep -q -- '--- SKIP:' "$tmp/log"; then exit 1; fi
for test in "${tests[@]}"; do
  [[ $(grep -cF -- "--- PASS: TestM36$test (" "$tmp/log") == 3 ]] || {
    echo "expected three passes: TestM36$test" >&2
    exit 1
  }
done
echo "M36 HTTP ${1:-core}: 3 rounds passed"
