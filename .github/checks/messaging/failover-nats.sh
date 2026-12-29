#!/usr/bin/env bash
# Three file-backed JetStream nodes share only an isolated container's loopback.
set -euo pipefail
cd "$(dirname "$0")/../../.."
export GOWORK=off GOTOOLCHAIN=local
tmp=$(mktemp -d)
trap 'rm -rf -- "$tmp"' EXIT
go version
# The NATS image contains no libc. Keep the race detector, link statically.
go test -mod=readonly -race -tags netgo,osusergo -ldflags='-linkmode external -extldflags -static' \
  -c -o "$tmp/nats.test" ./queue/nats
chmod 755 "$tmp/nats.test"
docker run --rm --network none --read-only --user 65534:65534 --tmpfs /tmp:size=128m,mode=1777 \
  --mount "type=bind,source=$tmp/nats.test,target=/nats.test,readonly" \
  -e M38_NATS=1 --entrypoint /nats.test nats:2.11.8 \
  -test.run '^TestM38JetStreamFailover$' -test.v -test.count=1 -test.timeout=100s | tee "$tmp/log"
grep -q '^--- PASS: TestM38JetStreamFailover (' "$tmp/log"
if grep -q -- '--- SKIP:' "$tmp/log"; then exit 1; fi
