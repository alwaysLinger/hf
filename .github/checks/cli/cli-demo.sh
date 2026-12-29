#!/usr/bin/env bash
# Build an isolated consumer, relocate the sources, then deploy only the binary.
set -euo pipefail
cd "$(dirname "$0")/../../.."
root=$PWD
work=$(mktemp -d)
trap 'rm -rf -- "$work"' EXIT
export GOWORK=off GOTOOLCHAIN=local GORACE=atexit_sleep_ms=0
unset HF_HTTP_ADDR HF_HTTP_MAX_JSON_BYTES HF_SHUTDOWN_GRACE HF_ORDER_DIR
go version
hf=${HF_BIN:-"$work/hf"}
if [[ -z ${HF_BIN:-} ]]; then
    go build -o "$hf" ./cmd/hf
elif [[ "$hf" != /* || ! -x "$hf" ]]; then
    echo "HF_BIN must be an absolute path to an executable" >&2
    exit 2
fi
cd "$work"
export GOPROXY=off GOMODCACHE="$work/empty-modcache"
"$hf" new source example.org/storefront
mv source relocated
cd relocated
grep -Fxq /var/ .gitignore
grep -Fxq /bin/ .gitignore
"$hf" check .
go vet -mod=readonly ./...
go test -mod=readonly -race -count=1 -v ./...
mkdir ../deploy
go build -mod=readonly -trimpath -o ../deploy/storefront .
echo "offline project moved and built with empty module cache"
cd ../deploy
python3 "$root/.github/checks/cli/cli-demo.py"
