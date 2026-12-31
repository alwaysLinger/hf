#!/usr/bin/env bash
# Build from an empty directory. No running services or remote module upload.
set -euo pipefail
cd "$(dirname "$0")/../../.."
export GOWORK=off GOTOOLCHAIN=local GORACE=atexit_sleep_ms=0
unset HF_ENV HF_CONFIG_DIR HF_HTTP_ADDR HF_HTTP_MAX_JSON_BYTES HF_SHUTDOWN_GRACE
for name in ${!HF_CFG__@}; do unset "$name"; done
go version
python3 -B .github/checks/application/starter-options.py
unset HF_API_READER HF_API_WRITER
work=$(mktemp -d)
trap 'chmod -R u+w "$work"; rm -rf -- "$work"' EXIT
version=$(cat VERSION)
module=github.com/hyperf/hf
go build -mod=readonly -o "$work/hf" ./cmd/hf
go build -mod=readonly -o "$work/stage" ./internal/modproxy
go list -deps -mod=readonly ./starter/... >/dev/null
mkdir -p "$work/old"
printf 'module %s\n\ngo 1.26.0\n' "$module" >"$work/old/go.mod"
"$work/stage" "$work/old" "$work/proxy" v0.0.1
"$work/stage" . "$work/proxy" "$version"
cd "$work"
export GONOPROXY=none GOPROXY=off
(
  export GOMODCACHE="$work/empty"
  ./hf new --preset minimal tiny example.org/mini
  ./hf doctor tiny
  [[ ! -e tiny/go.sum && -f tiny/framework/cache/lru/cache.go ]]
  [[ -z $(find tiny/framework/cache -maxdepth 1 -name '*.go' -print) ]]
  (cd tiny/framework && go test -mod=readonly ./cache/lru)
  HF_APP_VERSION=1.2.0 HF_APP_COMMIT=abc1234 ./hf build tiny
  mv tiny/dist deployed
  cd deployed
  sha256sum -c SHA256SUMS
  HF_ENV=missing ./app --help --json | python3 -c 'import json,sys; assert [c["name"] for c in json.load(sys.stdin)["commands"]] == ["serve","app info","app preflight","describe routes","help","list","version"]'
  HF_ENV=missing ./app list --json > "$work/list.json"
  HF_ENV=missing ./app --help --json | cmp - "$work/list.json"
  HF_ENV=missing ./app help app info | grep -Fx "Usage: app app info"
  HF_ENV=missing ./app describe routes --path /healthz --method get | grep -Fx "GET /healthz"
  HF_ENV=missing ./app --version --json > "$work/version.json"
  HF_ENV=missing ./app version --json | cmp - "$work/version.json"
  python3 - "$work/version.json" <<'PYTHON'
import json, sys
with open(sys.argv[1]) as f:
    version = json.load(f)
assert (version["application"], version["version"], version["commit"]) == ("mini", "1.2.0", "abc1234")
assert version["hf_framework"] == "local"
PYTHON
  export HF_CONFIG_DIR=../tiny/config
  [[ $(./app app info) == "name=app-local env=local features=http" ]]
  [[ $(HF_ENV=prod HF_CFG__APP__NAME=store ./app app info) == "name=store env=prod features=http" ]]
  if HF_ENV=missing ./app app info >fail 2>&1; then exit 1; fi
  grep -q 'missing.json' fail
  if HF_CFG__HTTP__MAX_JSON_BYTES=bad-private-value ../hf doctor ../tiny >fail 2>&1; then exit 1; fi
  grep -q 'HF_CFG__HTTP__MAX_JSON_BYTES' fail
  ! grep -q bad-private-value fail || exit 1
  echo "empty cache minimal, relocated binary, profile precedence, missing file and redaction passed"
)
for selection in rpc,metrics orm cache queue schedule; do
  ./hf new --with "$selection" "$selection"
  (
    cd "$selection"
    case "$selection" in
      rpc,metrics)
        ../hf make api notes
        ../hf make rpc inventory
        ../hf make component welcome
        if ../hf make component bad__key >fail 2>&1;then exit 1;fi
        [[ ! -e modules/component_bad__key ]]
        [[ $(go run -mod=readonly . component welcome demo) == welcome:demo ]]
        echo "API router, RPC registration and component co-exist with metrics"
        ;;
      orm)
        [[ -f framework/cache/lru/cache.go && ! -e modules/app/redis.go ]]
        [[ -z $(find framework/cache -maxdepth 1 -name '*.go' -print) ]] ;;
      cache) [[ -f framework/cache/cache.go && -f framework/cache/lru/cache.go && -e modules/app/orm.go && ! -e modules/app/queue.go ]] ;;
      queue) [[ ! -e framework/schedule && ! -e modules/app/orm.go ]] ;;
      schedule)
        [[ -e modules/app/queue.go && -e modules/app/schedule.go ]]
        ../hf build .
        [[ $(HF_CFG__REDIS__ADDR=127.0.0.1:1 ./dist/app schedule list) == "tick UTC 0 * * * * *" ]]
        HF_CFG__SCHEDULE__RULE='*/15 * * * * *' ./dist/app schedule list --json |
          python3 -c 'import json,sys; assert json.load(sys.stdin) == [{"name":"tick","zone":"UTC","rule":"*/15 * * * * *"}]'
        if HF_CFG__SCHEDULE__RULE=invalid ./dist/app schedule list >fail 2>&1; then exit 1; fi
        grep -F "invalid schedule rule" fail
        if ./dist/app schedule list --once >fail 2>&1; then exit 1; fi
        grep -F "usage: schedule list" fail
        ;;
    esac
    ../hf check .
    go test -mod=readonly -race -count=1 ./...
    go run -mod=readonly . app info
  )
done
for pair in '--with typo' '--with queue-core,queue-core' '--with schedule-local,schedule' '--with rpc,rpc' '--preset fake' '--preset orders --with queue' '--require invalid';do
  read -r -a args <<< "$pair"
  if ./hf new "${args[@]}" partial >fail 2>&1;then exit 1;fi
  [[ ! -e partial && -z $(find . -maxdepth 1 -name ".hf-new-*" -print) ]]
done
echo "five component selections built; invalid projects leave no destination"

# Probe version drift with an empty older framework and a newer full one.
# Only synthetic versions of this module bypass public checksum lookup.
export GOPROXY="file://$work/proxy,file://$(go env GOMODCACHE)/cache/download"
export GONOSUMDB="$module" GOMODCACHE="$work/pin-cache"
for selection in '--preset service' '--with cache-store' '--with queue-core' '--with queue-redis' '--with schedule-local'; do
  read -r -a flags <<< "$selection"
  if ./hf new --json --require v0.0.1 "${flags[@]}" incompatible >fail.json 2>fail; then exit 1; fi
  [[ ! -e incompatible && -z $(find . -maxdepth 1 -name ".hf-new-*" -print) ]]
  python3 -c 'import json,sys; error=json.load(sys.stdin)["error"]; assert error["code"]=="framework_incompatible" and "--require" in error["hint"]' <fail.json
done
./hf new --preset service --require "$version" pinned example.org/pinned
cd pinned
[[ ! -e framework ]]
! grep -q '^replace' go.mod || exit 1
../hf doctor . | grep -Fx "framework $module $version"
go mod verify
../hf build .
HF_ENV=missing ./dist/app --help --json > "$work/built.json"
(cd modules/app && ../../../hf list --app --json) > "$work/discovered.json"
cmp "$work/built.json" "$work/discovered.json"
(cd modules/app && HF_ENV=missing ../../../hf run --help --json) > "$work/run.json"
cmp "$work/built.json" "$work/run.json"
[[ $(../hf run app info) == "name=app-local env=local features=http,rpc,orm,cache,queue,schedule,metrics" ]]
(cd dist && sha256sum -c SHA256SUMS)
go test -mod=readonly -race -count=1 ./...
[[ $(go run -mod=readonly . app info) == "name=app-local env=local features=http,rpc,orm,cache,queue,schedule,metrics" ]]
echo "pinned service without replace, absent framework packages cannot silently upgrade"

# Probe the application's injected clients. Opening these pools must stay lazy.
cat > modules/app/client_check.go <<'GO'
package app

import (
    "context"
    "database/sql"
    "errors"

    "github.com/redis/go-redis/v9"
)

//hyperf:command clients check
func CheckClients(_ context.Context, _ []string, client *redis.Client, db *sql.DB) (string, error) {
    o := client.Options()
    if o.DB != 4 || o.Username != "probe" || o.MaxRetries != 0 || o.PoolSize != 17 || db.Stats().MaxOpenConnections != 6 {
        return "", errors.New("injected clients do not honor project settings")
    }
    return "configured", nil
}
GO
../hf generate .
[[ $(HF_CFG__REDIS__DB=4 HF_CFG__REDIS__USERNAME=probe HF_CFG__REDIS__MAX_RETRIES=-1 \
    HF_CFG__REDIS__POOL_SIZE=17 HF_CFG__DATABASE__MAX_OPEN=6 go run -mod=readonly . clients check) == configured ]]
