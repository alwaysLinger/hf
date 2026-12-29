#!/usr/bin/env bash
# Run both the Go client and its five Redis processes on private loopback.
set -euo pipefail
cd "$(dirname "$0")/../../.."
export GOWORK=off GOTOOLCHAIN=local
tmp=$(mktemp -d)
trap 'rm -rf -- "$tmp"' EXIT
go version
go test -race -mod=readonly -c -o "$tmp/redisstream.test" ./queue/redisstream
chmod 755 "$tmp/redisstream.test"
docker run --rm --network none --user redis \
  --mount "type=bind,source=$tmp/redisstream.test,target=/tmp/redisstream.test,readonly" \
  -e M37_SENTINEL=1 --entrypoint /tmp/redisstream.test redis:8.0 \
  -test.run '^TestM37SentinelFailover$' -test.v -test.count=1 -test.timeout=90s | tee "$tmp/results"
grep -q '^--- PASS: TestM37SentinelFailover (' "$tmp/results"
if grep -q -- '--- SKIP:' "$tmp/results"; then exit 1; fi
