#!/usr/bin/env bash
# Exercise the archived candidate even if the caller is reviewing a later commit.
set -euo pipefail
cd -P "$(dirname "$0")/.."
if [[ $# != 1 || ( $1 != contracts && $1 != queue && $1 != recovery ) ]]; then
  echo 'usage: bash scripts/m40-candidate.sh contracts|queue|recovery' >&2
  exit 2
fi
export GOWORK=off GOTOOLCHAIN=local GORACE=atexit_sleep_ms=0
candidate=140a59e3ff5b4873545dd1a9c2a8114d8796bdb0
beta=427945e166552b2499e9e1eb25f88aced9f6989b
previous=618fea93c2964af1e8b54e949a3fee97d09c15dd
tmp=$(mktemp -d)
trap 'rm -rf -- "$tmp"' EXIT
extract() {
  git merge-base --is-ancestor "$1" "$candidate"
  mkdir "$tmp/$1"
  git archive "$1" | tar -x -C "$tmp/$1"
}
git merge-base --is-ancestor "$candidate" HEAD
extract "$candidate"
echo "M40 $1 $candidate"
go version
case "$1" in
  contracts)
    for base in "$beta" "$previous"; do
      extract "$base"
      echo "API baseline $base"
      (cd "$tmp/$candidate" && go run -mod=readonly ./src/internal/apicheck -base-root "$tmp/$base" -check plans/m39/api.txt)
    done
    cd "$tmp/$candidate"
    go build -mod=readonly -trimpath -o "$tmp/hf" ./src/cmd/hf
    python3 scripts/m7-licenses.py --check --hf "$tmp/hf"
    python3 scripts/m36-records.py --offline
    tests=(TestM15ScopeCancellation TestM15ScopeHTTP TestBindAuthorizationAndCancellation TestCancellationAtEntryAndAfterReceived)
    pattern=$(IFS='|'; echo "${tests[*]}")
    go test -race -count=1 -mod=readonly -v -run "^($pattern)$" ./src/di ./src/kernel ./src/web | tee "$tmp/scope"
    for test in "${tests[@]}"; do
      [[ $(grep -c "^--- PASS: $test (" "$tmp/scope") == 1 ]]
    done
    if grep -q -- '--- SKIP:' "$tmp/scope"; then exit 1; fi
    ;;
  queue)
    cd "$tmp/$candidate"
    bash scripts/m29-queue.sh live
    bash scripts/m37-sentinel.sh
    ;;
  recovery)
    # Supply the isolated M37 MySQL, Redis and PostgreSQL services first.
    cd "$tmp/$candidate"
    bash scripts/m37-recovery.sh live
    bash scripts/m37-recovery.sh replica
    ;;
esac
echo "M40 $1 passed"
