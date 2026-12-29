#!/usr/bin/env bash
# Usage: S1_ARCHIVE=/path/to/s1.tgz bash run.sh NEW_DIRECTORY
set -euo pipefail
umask 077
here="$(cd "$(dirname "$0")" && pwd)"
[[ $# == 1 ]] || { echo 'Specify a new output directory'; exit 2; }
mkdir "$1"
out="$(cd "$1" && pwd)"
mkdir "$out/cases" "$out/raw"
tmp="$(mktemp -d)"
trap 'rm -rf -- "$tmp"' EXIT
export GOTOOLCHAIN=local GOWORK=off GOMAXPROCS=1 GOMEMLIMIT=575MiB CGO_ENABLED=1 GOFLAGS="-p=1 -buildvcs=false -mod=readonly" TZ=UTC
unset TEST_MYSQL_DSN TEST_POSTGRES_DSN
(cd "$here"; sha256sum -c preflight.sha256) >"$out/raw/preflight.log"
if [[ -n ${S1_ARCHIVE:-} ]]; then cp "$S1_ARCHIVE" "$tmp/src.tgz"; else
 curl -fsSL --retry 2 https://codeload.github.com/QuantumNous/new-api/tar.gz/refs/tags/v1.0.0-rc.53 -o "$tmp/src.tgz"
fi
(cd "$tmp"; echo '313db893ea5a43d42d155f765c466ac3b66a5d2e503fe550b1fbb67cae64304b  src.tgz' | sha256sum -c -; sha256sum src.tgz; go version) > "$out/raw/environment.txt"
tar -xzf "$tmp/src.tgz" -C "$tmp"
cd "$tmp/new-api-1.0.0-rc.53"
sha256sum controller/prefill_group.go model/prefill_group.go go.mod go.sum >> "$out/raw/environment.txt"
cd controller
for unit in capture fixture inject; do cp "$here/$unit.go.in" "zz_$unit"_test.go; done
go test -c -o "$tmp/collect" prefill_group.go zz_{capture,fixture,inject}_test.go > "$out/raw/build.log" 2>&1 || { tail -25 "$out/raw/build.log";exit 1; }
export SOFT_PLAN="$here/plan.json" SOFT_OUT="$out/cases"
"$tmp/collect" -test.v -test.count=1 -test.run='^TestSoftCapture$' -test.timeout=60s > "$out/raw/capture.log" 2>&1 || { tail -25 "$out/raw/capture.log";exit 1; }
mkdir "$tmp/repeat"
SOFT_OUT="$tmp/repeat" "$tmp/collect" -test.v -test.count=1 -test.run='^TestSoftCapture$' -test.timeout=60s > "$out/raw/repeat.log" 2>&1
diff -r "$tmp/repeat" "$out/cases"
echo 'Byte-identical repeated captures' >>"$out/raw/environment.txt"
cd "$out"
find cases -type f | LC_ALL=C sort | xargs sha256sum > raw/captures.sha256
