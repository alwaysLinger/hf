#!/usr/bin/env bash
# Run in a new directory with Go 1.26.12 or Go 1.27.0. No network or external DB.
set -euo pipefail
cd "$(dirname "$0")"
export GOWORK=off GOTOOLCHAIN=local GOPROXY=off GOFLAGS='-buildvcs=false -p=2'
tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT
go version
(cd hfdiff && go test -count=1 ./... && go vet ./... && go build -o "$tmp/hfdiff" .)
go vet extra/review.go
go build -o "$tmp/review" extra/review.go
expect() {
 local code=$1 actual=0 label=$2
 shift 2
 echo "===== $label ====="
 "$@" || actual=$?
 if [[ "$code" != "$actual" ]]; then echo "exit $actual, expected $code" >&2; exit 1; fi
 echo "exit $actual as expected"
}
expect 0 'A. original vs itself' bash common/check.sh "$tmp/hfdiff" http gotify/cases/original gotify/cases/original
expect 1 'B. original vs acceptance criteria' bash common/check.sh "$tmp/hfdiff" http gotify/expect gotify/cases/original
expect 0 'C. guarded worker' bash common/check.sh "$tmp/hfdiff" http gotify/expect gotify/cases/guard
expect 1 'D. early notification' bash common/check.sh "$tmp/hfdiff" http gotify/expect gotify/cases/early
expect 1 'E. exact message change' bash common/check.sh "$tmp/hfdiff" http newapi/expect newapi/cases/wording
expect 0 'F. allowed translation' bash extra/review.sh "$tmp/hfdiff" "$tmp/review" extra/newapi.json newapi/expect newapi/cases/wording
expect 1 'G. wrong error category' bash extra/review.sh "$tmp/hfdiff" "$tmp/review" extra/newapi.json newapi/expect newapi/cases/wrong_message
expect 1 'H. wrong target, equal counts' bash common/check.sh "$tmp/hfdiff" http newapi/expect newapi/cases/wrong_target
expect 1 'I. wrong target, equal final state' bash common/check.sh "$tmp/hfdiff" http newapi/expect newapi/cases/converge
expect 0 'J. successful retry' bash common/check.sh "$tmp/hfdiff" drain delivery/expect delivery/cases/ack-retry
expect 0 'K. drain cannot see early publication' "$tmp/hfdiff" drain --key case delivery/expect/drain.json delivery/cases/rollback-leak/drain.json
expect 1 'L. rollback checkpoint detects it' bash common/check.sh "$tmp/hfdiff" drain delivery/expect delivery/cases/rollback-leak
echo 'All 12 demonstrations verified.'
