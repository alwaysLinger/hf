#!/usr/bin/env bash
# Check the exact reviewed source, including the four scope/cancellation witnesses.
set -euo pipefail
cd -P "$(dirname "$0")/.."
export GOWORK=off GOTOOLCHAIN=local GORACE=atexit_sleep_ms=0
candidate=df357ce818b7b8d5dd9e5b176302b0c1b2c936b8
before=9408c9c7b08280c264d7ae1868792359a32c4dd1
tmp=$(mktemp -d)
trap 'rm -rf -- "$tmp"' EXIT
go version
for rev in "$before" "$candidate"; do
  git merge-base --is-ancestor "$rev" HEAD
  mkdir "$tmp/$rev"
  git archive "$rev" | tar -x -C "$tmp/$rev"
done
cd "$tmp/$candidate"
go run -mod=readonly ./src/internal/apicheck -base-root "$tmp/$before" -check plans/m41/api.txt
tests=(TestM15ScopeCancellation TestM15ScopeHTTP TestBindAuthorizationAndCancellation TestCancellationAtEntryAndAfterReceived)
pattern=$(IFS='|'; echo "${tests[*]}")
go test -race -mod=readonly -count=1 -v -run "^($pattern)$" ./src/di ./src/kernel ./src/web | tee "$tmp/log"
for test in "${tests[@]}"; do
  [[ $(grep -c "^--- PASS: $test (" "$tmp/log") == 1 ]]
done
if grep -q -- '--- SKIP:' "$tmp/log"; then exit 1; fi
echo "M42 contracts: $candidate and four scope/cancellation witnesses passed"
go test -race -mod=readonly -count=1 -v -run '^TestCacheRefusedDialRetention$' ./src/cache | tee "$tmp/dials"
[[ $(grep -c '^--- PASS: TestCacheRefusedDialRetention (' "$tmp/dials") == 1 ]]
for count in 512 1024; do
  [[ $(grep -cF "misses=$count allocated=" "$tmp/dials") == 1 ]]
done
