#!/usr/bin/env bash
# Run exactly the same refusal probe against the previous and fixed modules.
set -euo pipefail
cd -P "$(dirname "$0")/.."
export GOWORK=off GOTOOLCHAIN=local GORACE=atexit_sleep_ms=0
old=9408c9c7b08280c264d7ae1868792359a32c4dd1
fixed=df357ce818b7b8d5dd9e5b176302b0c1b2c936b8
work=$(mktemp -d)
trap 'rm -rf -- "$work"' EXIT
testfile=src/cache/dial_retention_test.go
go version
for rev in "$old" "$fixed"; do
  mkdir "$work/$rev"
  git archive "$rev" | tar -x -C "$work/$rev"
  git show "$fixed:$testfile" > "$work/$rev/$testfile"
  (
    cd "$work/$rev"
    version=$(go list -mod=readonly -m -f '{{.Version}}' github.com/redis/go-redis/v9)
    echo "$rev $version"
    status=0
    go test -mod=readonly -race -count=1 -v -run '^TestCacheRefusedDialRetention$' ./src/cache >"$work/log" 2>&1 || status=$?
    if [[ $rev == "$old" ]]; then
      if [[ $version != v9.17.2 || $status != 1 ]] ||
         ! grep -Eq 'retained [0-9]+ dial queue objects after 1024 refused reads' "$work/log" ||
         grep -Eq 'WARNING: DATA RACE|panic:' "$work/log"; then
        cat "$work/log" >&2
        exit 1
      fi
    elif [[ $version != v9.17.3 || $status != 0 ]] ||
         ! grep -q '^--- PASS: TestCacheRefusedDialRetention (' "$work/log"; then
      cat "$work/log" >&2
      exit 1
    fi
    for n in 512 1024; do
      [[ $(grep -cF "misses=$n allocated=" "$work/log") == 1 ]]
      grep -oE "misses=$n allocated=[0-9]+ live=[0-9]+ bytes=[0-9]+" "$work/log"
    done
  )
done
echo 'M42: retained dial queue reproduced on v9.17.2 and bounded on v9.17.3'
