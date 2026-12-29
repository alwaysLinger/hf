#!/usr/bin/env bash
# Disposable MySQL and Redis fixtures only, both bound to loopback.
set -euo pipefail
cd "$(dirname "$0")/../../.."
export GOWORK=off GOTOOLCHAIN=local GORACE=atexit_sleep_ms=0
unset HF_ENV HF_CONFIG_DIR HF_HTTP_ADDR HF_HTTP_MAX_JSON_BYTES HF_SHUTDOWN_GRACE HF_JOB_DIR
for name in ${!HF_CFG__@}; do unset "$name"; done
go version
work=$(mktemp -d)
trap 'rm -rf -- "$work"' EXIT
go build -mod=readonly -o "$work/hf" ./cmd/hf
"$work/hf" new --preset service "$work/shop" example.org/shop
"$work/hf" make service greeting "$work/shop"
[[ ! -e "$work/shop/modules/hfjobs" && ! -e "$work/shop/modules/hfrpc" ]]
"$work/hf" doctor "$work/shop"
(cd "$work/shop" && go test -mod=readonly -race -count=1 ./...)
"$work/hf" build "$work/shop"
mv "$work/shop/dist" "$work/deployed"
mv "$work/shop/config" "$work/settings"
(cd "$work/deployed" && sha256sum -c SHA256SUMS)
python3 -B .github/checks/application/contracts-flow.py "$work"
