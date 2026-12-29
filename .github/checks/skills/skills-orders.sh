#!/usr/bin/env bash
# Live check against the disposable MySQL 8.4 service in the data suite.
# Installs the catalog but never invokes an assistant or uses an application DSN.
set -euo pipefail
cd -P "$(dirname "$0")/../../.."
cases=$PWD/.github/checks/skills/orders
work=$(mktemp -d)
trap 'rm -rf -- "$work"' EXIT
export GOTOOLCHAIN=local GOWORK=off GOFLAGS= GORACE=atexit_sleep_ms=0
unset HF_ENV HF_CONFIG_DIR HF_SECRETS_DIR HF_HTTP_ADDR HF_HTTP_MAX_JSON_BYTES HF_SHUTDOWN_GRACE
for name in ${!HF_CFG__@}; do unset "$name"; done
export SHOP_TEST_DSN='m3:m3test@tcp(127.0.0.1:13306)/m3test'
hf="$work/hf"
go build -mod=readonly -o "$hf" ./cmd/hf
export GOPROXY=off GONOPROXY=none GOVCS='*:off'
"$hf" new --with database "$work/shop" example.org/shop
cd "$work/shop"
HOME="$work/home" "$hf" skills install --offline
cp -R "$cases/seed" modules/orders
echo 'local review in progress' > NOTES.txt
mkdir "$work/original"
cp -R NOTES.txt framework go.mod go.sum .agents "$work/original/"

# The application tests use the same table names. Only add the black-box
# tests after all package tests finish, so packages cannot race for ownership.
check_app() {
    "$hf" generate .
    "$hf" check .
    go test -mod=readonly -race -count=1 -timeout=90s -v ./... | tee "$work/app.log"
    grep -q '^--- PASS: TestApp ' "$work/app.log"
    if grep -q -- '--- SKIP:' "$work/app.log"; then exit 1; fi
    for file in NOTES.txt framework go.mod go.sum .agents; do
        diff -r "$work/original/$file" "$file"
    done
    cp "$cases/acceptance_test.go" .
}

# A generic failure (build, connection, timeout, bad response) is not evidence
# that the assertions actually detect both regressions.
reject() {
    local test=$1 marker=$2
    if go test -mod=readonly -race -count=1 -timeout=90s -v -run "^$test$" . > "$work/failure" 2>&1; then
        echo "Faulty implementation passed $test" >&2
        exit 1
    fi
    cat "$work/failure"
    grep -q "^--- FAIL: $test " "$work/failure"
    grep -Fq "$marker:" "$work/failure"
    if grep -Eq 'WARNING: DATA RACE|panic:|--- SKIP:' "$work/failure"; then exit 1; fi
}

check_app
reject TestRefund REFUND_PARTIAL_COMMIT
reject TestPayment PAYMENT_DOUBLE_CREDIT
rm acceptance_test.go
cp "$cases"/reference/*.go modules/orders/
check_app
for test in TestPaymentReplay TestRefundRollback; do
    grep -q "^--- PASS: $test " "$work/app.log"
done
go test -mod=readonly -race -count=1 -timeout=90s -v -run '^Test(Refund|Payment)$' . | tee "$work/http.log"
for test in TestRefund TestPayment; do
    grep -q "^--- PASS: $test " "$work/http.log"
done
echo 'Order checks passed: two faulty handlers detected, rollback and durable replay verified'
