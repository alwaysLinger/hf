#!/usr/bin/env bash
set -euo pipefail
cd "$(dirname "$0")/../../.."
export GOWORK=off GOTOOLCHAIN=local GORACE=atexit_sleep_ms=0
unset M21_PHP
case "${1:-core}" in
  core) count=3 ;;
  php)
    : "${HYPERF_PHP_HOME:?provide the pinned PHP runtime}"
    export M21_PHP=1
    count=1 ;;
  *) echo "usage: bash .github/checks/core/http-boundaries.sh [core|php]" >&2; exit 2 ;;
esac
go version
log=$(mktemp)
trap 'rm -f -- "$log"' EXIT
go test -race -mod=readonly -count="$count" -timeout=2m -v -run '^TestM21' ./web | tee "$log"
if grep -q -- '--- SKIP:' "$log"; then exit 1; fi
for test in HTTPValidation CommittedResponse InterruptedUpload; do
  [[ $(grep -c "^--- PASS: TestM21$test " "$log") == "$count" ]]
done
if [[ "${M21_PHP:-}" == 1 ]]; then
  grep -Fq 'M21 PHP validator: 10 inputs verified' "$log"
fi
echo "M21 HTTP checks passed ($count rounds)"
