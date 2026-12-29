#!/usr/bin/env bash
# Reuse the just-built scratch image from starter-image.sh. No live credentials.
set -euo pipefail
image=${1:?local test image required}
[[ "$image" == hf-m16-* && -f config/production.json ]]
testdir=$(mktemp -d)
cid=
cleanup() {
  if [[ -n $cid ]]; then docker rm -f "$cid" >/dev/null || true; fi
  rm -rf -- "$testdir"
}
trap cleanup EXIT
mkdir "$testdir/mounted"
printf '%s\n' 'fixture:test@tcp(127.0.0.1:3306)/fixture' > "$testdir/mounted/database.dsn"
printf '%s\n' 'fixture-password' > "$testdir/mounted/redis.password"
chmod 0755 "$testdir/mounted"
chmod 0444 "$testdir/mounted/"*
cid=$(docker run -d --read-only --cap-drop ALL -p 127.0.0.1::8080 \
  -v "$PWD/config:/config:ro" -v "$testdir/mounted:/run/hf:ro" \
  -e HF_ENV=production -e HF_SECRETS_DIR=/run/hf -e HF_CFG__APP__NAME=fixture \
  -e HF_CFG__REDIS__ADDR=127.0.0.1:6379 -e HF_CFG__REDIS__PREFIX=m18_fixture \
  -e HF_CFG__HF_DEPLOYMENT__DRAIN_DELAY=4s "$image")
endpoint="http://$(docker port "$cid" 8080/tcp)"
status() { curl -sS --max-time 2 -o /dev/null -w '%{http_code}' "$endpoint/$1"; }
[[ $(curl -fsS --retry 5 --retry-all-errors --max-time 5 "$endpoint/healthz") == ok ]]
[[ $(status unknown) == 404 ]]
docker kill --signal=TERM "$cid" >/dev/null
for i in {1..40}; do
  [[ $(status unknown) == 503 ]] && break
  sleep 0.05
done
[[ $(status unknown) == 503 && $(status healthz) == 200 && $(status readyz) == 503 ]]
[[ $(timeout 15 docker wait "$cid") == 0 ]]
echo 'M18 production image: mounted secrets, non-root read-only process, admission 404 -> 503, health 200, SIGTERM exit 0'
