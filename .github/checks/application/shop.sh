#!/usr/bin/env bash
# Only "live" requires a disposable loopback MySQL and Redis pair.
set -euo pipefail
cd "$(dirname "$0")/../../.."
root=$PWD
checks=$root/.github/checks/application
work=$(mktemp -d)
trap 'rm -rf -- "$work"' EXIT
export GOWORK=off GOTOOLCHAIN=local GOPROXY=off GONOPROXY=none GORACE=atexit_sleep_ms=0
unset HF_RPC_NODES HF_RPC_ETCD HF_RPC_CONSUL HF_RPC_NACOS HF_PORTAL_TENANT HF_AUDIT_JOBS M3_INJECT
unset HF_ENV HF_CONFIG_DIR HF_HTTP_ADDR HF_HTTP_MAX_JSON_BYTES HF_SHUTDOWN_GRACE
for name in ${!HF_CFG__@}; do unset "$name"; done
case "${1:-core}" in
    core) live=false ;;
    live)
        live=true
        export M3_DB_PORT=13306
        go build -mod=readonly -o "$work/bridge" ./cmd/bridge
        "$work/bridge" init
        ;;
    *) echo "usage: bash .github/checks/application/shop.sh [core|live]" >&2; exit 2 ;;
esac
go build -mod=readonly -o "$work/hf" ./cmd/hf

reject_binding() {
    if ../hf generate . >failure 2>&1; then echo "expected $1" >&2; exit 1; fi
    cat failure
    for message in "$@"; do grep -qF "$message" failure; done
}

for mode in products checkout both; do
    echo "Shop assembly: $mode"
    mkdir -p "$work/$mode/modules"
    cd "$work/$mode"
    cp "$root"/go.{mod,sum} .
    go mod edit -module=example.org/shop -require=github.com/hyperf/hf@v0.0.0 -replace="github.com/hyperf/hf=$root"
    for module in products checkout; do
        if [[ $mode == both || $mode == "$module" ]]; then
            cp -R "$root/modules/$module" modules/
            rm -f "modules/$module/"zz_hyperf*.go "modules/$module/"*_test.go
        fi
    done
    if [[ $mode == products ]]; then
        reject_binding 'missing binding for *database/sql.DB' 'modules/products/products.go:'
    fi
    cp -R "$root/modules/shopresources" modules/
    if [[ $mode == products ]]; then
        cp -R modules/shopresources modules/duplicate
        reject_binding 'duplicate binding *database/sql.DB' 'modules/shopresources.Database' 'modules/duplicate.Database'
        rm -r modules/duplicate
    fi
    ../hf generate .
    python3 - <<'PY'
import json
from pathlib import Path

manifest = json.loads(Path("wired/manifest.json").read_text())
prefix = "example.org/shop/modules/"
for name in ("Database", "Cache"):
    if manifest["construction"].count(prefix+"shopresources."+name) != 1:
        raise SystemExit("expected one shared "+name)
edges = {e["symbol"]: e.get("inputs", []) for e in manifest["entries"]}
for symbol in ("products.NewCatalog", "checkout.NewJobs"):
    if Path("modules", symbol.split(".")[0]).is_dir():
        sources = [e.split(" <- ")[-1] for e in edges[prefix+symbol]]
        if sources[:2] != [prefix+"shopresources.Database", prefix+"shopresources.Cache"]:
            raise SystemExit(f"unexpected providers for {symbol}: {sources}")
PY
    if [[ -d modules/products ]]; then
        ../hf explain 'GET /products/{id}' . | tee products
        grep -qF 'modules/shopresources.Database' products
        grep -qF 'modules/shopresources.Cache' products
        if grep -qF 'modules/checkout' products; then echo 'product depends on checkout' >&2; exit 1; fi
        if $live; then
            sed 's|github.com/hyperf/hf/wired|example.org/shop/wired|' "$root/modules/products/products_test.go" > modules/products/products_test.go
            M8_LIVE=1 go test -race -mod=readonly -count=1 -v -run '^TestLiveProducts$' ./modules/products | tee live.log
            grep -q '^--- PASS: TestLiveProducts (' live.log
        fi
    fi
    if [[ -d modules/checkout ]]; then
        ../hf explain 'POST /orders' . | tee orders
        grep -qF 'modules/shopresources.Database' orders
        if $live; then
            sed 's|github.com/hyperf/hf/wired|example.org/shop/wired|' "$root/cmd/shop/main.go" > main.go
            go build -race -mod=readonly -o shop .
            python3 "$checks/order-flow.py" ./shop "$work/bridge"
        fi
    fi
done

# In the combined application replace only the two factory calls, leaving the
# generated registrations, resource ownership and the business modules intact.
mkdir orderstore
cp "$checks/testdata/shop/orderstore.go" orderstore/
cp "$checks/testdata/shop/lifetime_test.go" wired/
providers=modules/shopresources/resources.go
sed 's|github.com/hyperf/hf/interop/orderstore|example.org/shop/orderstore|' "$root/$providers" > "$providers"
grep -qF '"example.org/shop/orderstore"' "$providers"
../hf check .
go test -race -mod=readonly -count=1 -v ./wired | tee lifetime.log
for path in failure cancel close; do grep -q -- "--- PASS: TestShopLifetime/$path (" lifetime.log; done
