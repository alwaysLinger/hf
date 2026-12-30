#!/usr/bin/env bash
# Compile the handbook fixtures offline, with only the bundled runtime.
set -euo pipefail
cd "$(dirname "$0")/../../.."
root=$PWD
export GOWORK=off GOTOOLCHAIN=local GORACE=atexit_sleep_ms=0
unset HF_ENV HF_CONFIG_DIR HF_SECRETS_DIR HF_HTTP_ADDR HF_HTTP_MAX_JSON_BYTES HF_SHUTDOWN_GRACE
for name in ${!HF_CFG__@}; do unset "$name"; done
work=$(mktemp -d)
trap 'rm -rf -- "$work"' EXIT
go build -mod=readonly -o "$work/hf" ./cmd/hf
export GOPROXY=off GONOPROXY=none GOMODCACHE="$work/empty"
cd "$work"
./hf new --preset minimal hello example.org/hello
cd hello
../hf make service greeting
guide="$root/internal/acceptance/testdata/guide"
../hf make request --patch product
cp "$guide/product_patch_test.go" modules/request_product/
mkdir -p modules/status modules/notice
cp "$guide/status.go" modules/status/entry.go
cp "$guide/notice.go" modules/notice/entry.go
cp "$guide/snapshot_test.go" "$guide/nacos_test.go" modules/app/
cp "$guide/patch.go" "$guide/guarded_patch.go" "$guide/chunk.go" "$guide/category_stats.go" modules/app/
cp "$guide/greeting_test.go" "$guide/notify_test.go" "$guide/patch_test.go" .
../hf generate .
../hf check .
../hf explain 'GET /status/{name}'
../hf help --app service greeting --dir . | grep -Fx 'Usage: app service greeting TEXT'
(cd modules/service_greeting && ../../../hf help --app service greeting) | grep -Fx 'Usage: app service greeting TEXT'
go test -mod=readonly -race -count=1 ./...
[[ $(go run . service greeting 你好) == command:greeting:你好 ]]
[[ $(HF_CFG__SERVICES__GREETING__PREFIX=welcome go run . service greeting 你好) == command:welcome:你好 ]]
[[ $(go run . notice send) == audit,notify ]]
echo 'Guide: greeting, status route, snapshot expiry, Nacos recovery, PATCH, application test, fake dependencies and event listeners passed'
