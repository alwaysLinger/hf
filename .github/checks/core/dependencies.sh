#!/usr/bin/env bash
# Reuse the package tests in both the offline target and daily race runs.
set -euo pipefail
cd "$(dirname "$0")/../../.."
export GOWORK=off GOTOOLCHAIN=local GOPROXY=off GONOPROXY=none GORACE=atexit_sleep_ms=0
if [[ ${1:-} != mutations ]]; then
  tests=(TestCoreDependencies TestORMDependencies TestModelCacheDependencies
         TestDriverIndependentTransactions TestLocalStandardLibraryOnly TestM20Injection)
  pattern=$(IFS='|'; echo "${tests[*]}")
  go test -mod=readonly -race -count=1 -json -run "^($pattern)$" . ./database/transaction ./cache/lru ./internal/compiler |
    python3 -B .github/checks/core/support.py --verify-selected "${tests[@]}"
fi

# Run the same assertion in a disposable module. Neither a build failure
# nor a diagnostic naming just the final driver counts as detection.
tmp=$(mktemp -d)
trap 'rm -rf -- "$tmp"' EXIT
go test -mod=readonly -race -c -o "$tmp/check" .
cp go.mod go.sum "$tmp/"
go list -mod=readonly -deps -f '{{if and .Module .Module.Main}}{{.ImportPath}}{{end}}' ./queue ./interop/orderstore |
  cut -d/ -f4 | sort -u | while read -r dir; do cp -R -- "$dir" "$tmp/"; done
cd "$tmp"
hf=github.com/hyperf/hf
probe() {
  printf 'package queue\nimport _ "%s"\n' "$1" >queue/violation.go
  go build -race -mod=readonly ./queue
  if ./check -test.run '^TestCoreDependencies$/^queue$' >output 2>&1 ||
     ! grep -F "forbidden dependency: $hf/queue -> $2" output; then
    cat output >&2
    exit 1
  fi
}
probe github.com/go-sql-driver/mysql github.com/go-sql-driver/mysql
mkdir internal/bridge
printf 'package bridge\nimport _ "%s/interop/orderstore"\n' "$hf" > internal/bridge/bridge.go
probe "$hf/internal/bridge" "$hf/internal/bridge -> $hf/interop/orderstore"
