#!/usr/bin/env bash
# Re-record on a separate MySQL instance. No product CLI is used in this step.
set -eu -o pipefail
cd "$(dirname "$0")/.."
export G0C_ROOT="$(realpath "${G0C_ROOT:-../g0c}")"
export G0C_MYSQL_HOME="${G0D_MYSQL_HOME:-$(pwd)/../workg0d/source-mysql}"
hfpatch="$PWD/lab/idroute/key.patch"
tmp="$(mktemp -d)"
trap 'rm -rf -- "$tmp"' EXIT
export HGC_BIN="$tmp/bin"
mkdir "$tmp/bin" "$tmp/old" "$tmp/route" "$tmp/mysql"
sed 's/33417/33419/g' "$G0C_ROOT/lab/mysql/mysql.sh" >"$tmp/mysql/mysql.sh"
cp "$G0C_ROOT/lab/mysql/packages.sha256" "$tmp/mysql/"
(
 cd "$G0C_ROOT"
 go build -o "$HGC_BIN/kit" ./app/kit
 cp -R app domain engine go.mod go.sum "$tmp/old/"
 cp -R app domain engine scaffold go.mod go.sum "$tmp/route/"
 (cd "$tmp/route"
  patch --batch -p1 < "$hfpatch"
  gofmt -l engine/http.go
  go test ./...
  go build -o "$HGC_BIN/route" ./app/kit
 )
 cp lab/before/http-media.go.txt "$tmp/old/engine/http.go"
 cd "$tmp/old"
 go build -o "$HGC_BIN/old" ./app/kit
)
export HGC_DSN='g0c:localtest@tcp(127.0.0.1:33419)/g0c?timeout=2s&readTimeout=4s&writeTimeout=4s'
export HGC_NS="d_$(date +%s)_$RANDOM" HGC_REDIS="" HGC_LEGACY=0
export D_SQL="$tmp/mysql/mysql.sh"
export PYTHONDONTWRITEBYTECODE=1
bash "$D_SQL" run python3 lab/collect.py
