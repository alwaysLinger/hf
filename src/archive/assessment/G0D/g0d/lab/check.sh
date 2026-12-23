#!/usr/bin/env bash
set -euo pipefail
cd "$(dirname "$0")/.."
export GOWORK=off GOPROXY=off GOTOOLCHAIN=local PYTHONDONTWRITEBYTECODE=1
python3 -B lab/verify.py
tmp="$(mktemp -d)"
trap 'rm -rf -- "$tmp"' EXIT
# Rerun in a clean copy so the original experiment remains unchanged.
mkdir "$tmp/d"
cp -R product lab raw protocol.md preflight.sha256 "$tmp/d/"
cd "$tmp/d"
(
 cd product
 go test -count=1 ./...
 go vet ./...
 go build -buildvcs=false -trimpath -o "$tmp/hfdiff" .
 bash smoke.sh "$tmp/hfdiff"
 bash reader/run.sh
)
python3 lab/export_cases.py
python3 lab/experiment.py "$tmp/hfdiff"
python3 lab/page.py
python3 lab/verify.py
echo "G0-D replay OK"
