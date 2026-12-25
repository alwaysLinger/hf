#!/usr/bin/env bash
set -euo pipefail
cd "$(dirname "$0")/.."
root=$PWD
export GOWORK=off GOTOOLCHAIN=local GORACE=atexit_sleep_ms=0
unset HF_ENV HF_CONFIG_DIR HF_SECRETS_DIR HF_HTTP_ADDR HF_HTTP_MAX_JSON_BYTES HF_SHUTDOWN_GRACE M33_LIVE
for name in ${!HF_CFG__@}; do unset "$name"; done
work=$(mktemp -d)
containers=()
cleanup() {
  for id in "${containers[@]}"; do docker rm -f "$id" >/dev/null || true; done
  chmod -R u+w "$work"
  rm -rf -- "$work"
}
trap cleanup EXIT
trap 'exit 130' INT TERM
case "${1:-core}" in
  core)
    python3 scripts/m33-records.py
    tests=(TestComponentGraph TestComponentGraphErrors TestStarterComponents TestM15Components TestM16CompilerProfile TestSentryProvider)
    pattern=$(IFS='|'; echo "${tests[*]}")
    go test -mod=readonly -race -count=1 -v -run "^($pattern)$" \
      ./src ./src/cmd/hf ./src/internal/compiler ./src/sentry | tee "$work/core"
    for test in "${tests[@]}"; do grep -Fq -- "--- PASS: $test (" "$work/core"; done
    make generate
    go run -mod=readonly ./src/cmd/hf check .
    git diff --exit-code -- src
    ;;
  live)
    export M33_LIVE=1
    containers+=("$(docker run --rm -d -p 127.0.0.1:13306:3306 -e MYSQL_RANDOM_ROOT_PASSWORD=yes \
      -e MYSQL_DATABASE=m3test -e MYSQL_USER=m3 -e MYSQL_PASSWORD=m3test mysql:8.4)")
    containers+=("$(docker run --rm -d -p 127.0.0.1:16379:6379 redis:8.0)")
    ;;
  *) echo 'usage: m33-components.sh core|live' >&2; exit 2 ;;
esac
go build -mod=readonly -o "$work/hf" ./src/cmd/hf
go list -mod=readonly -deps ./src/components/... ./src/starter/... >/dev/null
module=github.com/hyperf/hyperf-go
version=$(cat VERSION)
args=()
if [[ -z "${M33_LIVE:-}" ]]; then
  go run -mod=readonly ./src/internal/modproxy . "$work/proxy" "$version"
  export GONOPROXY=none GOPROXY="file://$work/proxy,file://$(go env GOMODCACHE)/cache/download"
  export GONOSUMDB="$module" GOMODCACHE="$work/consumer-cache"
  args=(--require "$version")
else
  for _ in {1..75}; do
    if docker exec "${containers[0]}" mysql -h127.0.0.1 -um3 -pm3test m3test -e 'SELECT 1' >/dev/null 2>&1; then break; fi
    sleep 1
  done
  docker exec "${containers[1]}" redis-cli ping
  export GONOPROXY=none GOPROXY=off
fi
cd "$work"
./hf new "${args[@]}" --with sentry,database,queue,metrics checkout example.org/checkout
cd checkout
if [[ -z "${M33_LIVE:-}" ]]; then
  [[ ! -e framework && $(go list -m -f '{{.Version}}' "$module") == "$version" ]]
  go mod verify
else
  [[ -f framework/src/components/sentry/component.go && ! -e framework/src/starter/catalog ]]
fi
../hf component list > selected
printf '%s/src/components/%s\n' "$module" database "$module" queue "$module" redis "$module" sentry > expected
diff -u expected selected
../hf doctor .
../hf check .
../hf explain 'options queue' | grep -F 'config.Repository'
cp wired/manifest.json original.json
../hf generate .
cmp original.json wired/manifest.json
cp "$root/src/fixtures/m33/components_test.go.tmpl" components_test.go
go test -mod=readonly -race -count=1 -v ./... | tee "$work/results"
for test in TestComponentProfiles TestComponentHTTP ${M33_LIVE:+TestComponentLive}; do
  grep -Fq -- "--- PASS: $test (" "$work/results"
done
if [[ -z "${M33_LIVE:-}" ]]; then
  ../hf component add "$module/src/components/redis"
  ../hf component list | diff -u expected -
  ../hf component remove "$module/src/components/redis"
  cmp original.json wired/manifest.json
  ../hf check .
  echo "Pinned consumer: shared dependency deduplicated, direct import removed without losing queue dependency"
else
  cd "$work"
  ./hf new --with redis onlyredis
  ./hf new --with sentry onlysentry
  ./hf new --with cache,queue,metrics,sentry,rpc combined
  for project in onlyredis onlysentry combined; do
    (cd "$project" && ../hf check && go test -mod=readonly -count=1 ./...)
  done
  echo "Standalone Redis, standalone Sentry and combined cache + queue + metrics + Sentry + RPC passed"
fi
