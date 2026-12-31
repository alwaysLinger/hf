#!/usr/bin/env bash
# Disposable loopback services only. Never accept a caller-supplied endpoint.
set -euo pipefail
cd "$(dirname "$0")/../../.."
export GOWORK=off GOTOOLCHAIN=local GORACE=atexit_sleep_ms=0
unset HF_ENV HF_CONFIG_DIR HF_HTTP_ADDR HF_HTTP_MAX_JSON_BYTES HF_SHUTDOWN_GRACE
for name in ${!HF_CFG__@}; do unset "$name"; done
go version
export M3_DB_PORT=13306
M16_CATALOG_LIVE=1 go test -race -mod=readonly -count=1 -v ./starter/catalog -run '^TestM16CatalogLive$'
M16_TASKS_LIVE=1 go test -race -mod=readonly -count=1 -v ./starter/tasks -run '^TestM16TasksLive'
work=$(mktemp -d)
trap 'rm -rf -- "$work"' EXIT
go build -mod=readonly -o "$work/hf" ./cmd/hf
"$work/hf" new --preset service "$work/service" example.org/service
"$work/hf" doctor "$work/service"
(cd "$work/service" && go test -race -count=1 -mod=readonly ./... && cd framework && go test -mod=readonly ./... >/dev/null)
"$work/hf" build "$work/service"
mv "$work/service/dist" "$work/deployed"
mv "$work/service/config" "$work/settings"
(cd "$work/deployed" && sha256sum -c SHA256SUMS)
python3 -B .github/checks/application/starter-flow.py "$work"
python3 -B .github/checks/application/starter-options.py live
bash .github/checks/application/shop.sh live
