#!/usr/bin/env bash
# Native Linux Docker smoke test with no registry push and no backing services.
set -euo pipefail
cd "$(dirname "$0")/../../.."
root=$PWD
export GOWORK=off GOTOOLCHAIN=local GORACE=atexit_sleep_ms=0
unset HF_ENV HF_CONFIG_DIR HF_HTTP_ADDR HF_HTTP_MAX_JSON_BYTES HF_SHUTDOWN_GRACE
for name in ${!HF_CFG__@}; do unset "$name"; done
go version
work=$(mktemp -d)
image="hf-m16-$(basename "$work" | tr '[:upper:]' '[:lower:]')"
cid=
cleanup() {
  if [[ -n $cid ]];then docker rm -f "$cid" >/dev/null || true;fi
  docker image rm "$image" >/dev/null 2>&1 || true
  rm -rf -- "$work"
}
trap cleanup EXIT
go build -mod=readonly -o "$work/hf" ./cmd/hf
cd "$work"
./hf new --preset service service example.org/shop
CGO_ENABLED=0 ./hf build service
cd service
(cd dist && sha256sum -c SHA256SUMS)
docker build --quiet -t "$image" .
[[ $(docker inspect --type image -f '{{.Config.User}}' "$image") == 65532:65532 ]]
cid=$(docker run -d --read-only --cap-drop ALL -v "$PWD/config:/config:ro" -p 127.0.0.1::8080 "$image")
endpoint="http://$(docker port "$cid" 8080/tcp)"
[[ $(curl --fail --silent --show-error --retry 5 --retry-all-errors --max-time 5 "$endpoint/healthz") == ok ]]
[[ $(curl --silent --show-error -o /dev/null -w '%{http_code}' --max-time 5 "$endpoint/readyz") == 503 ]]
docker stop --time 10 "$cid" >/dev/null
[[ $(docker inspect -f '{{.State.ExitCode}}' "$cid") == 0 ]]
echo "scratch image: non-root, read-only, mounted config, health 200, unready 503, SIGTERM exit 0"

if [[ ${M18_IMAGE:-0} == 1 ]]; then bash "$root/.github/checks/core/stability-image.sh" "$image"; fi
