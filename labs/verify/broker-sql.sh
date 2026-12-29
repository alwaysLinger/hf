#!/usr/bin/env bash
set -euo pipefail
umask 077
out=${1:?provide new result directory}
mkdir "$out"
out=$(cd "$out" && pwd)
cd "$(dirname "$0")/../.."
export M3_DB_PORT=13306 GOWORK=off GOTOOLCHAIN=local GOMAXPROCS=2 GORACE=atexit_sleep_ms=0 PYTHONDONTWRITEBYTECODE=1
bin=$(mktemp -d)
trap 'rm -rf -- "$bin"' EXIT
go build -race -o "$bin/" ./cmd/shop ./cmd/bridge ./cmd/m4
for d in rabbit kafka;do
 (cd "labs/$d" && go build -race -o "$bin/$d" .)
done
go version > "$out/go-version.txt"
python3 labs/verify/brokers.py "$bin" "$out/rabbit" rabbit
bash labs/kafka/broker.sh python3 labs/verify/brokers.py "$bin" "$out/kafka" kafka
