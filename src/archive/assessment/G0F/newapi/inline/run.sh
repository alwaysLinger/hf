#!/usr/bin/env bash
# Compile the real controller with a modified fixture and run one fresh test process per variant.
set -euo pipefail
umask 077
here="$(cd "$(dirname "$0")" && pwd)"
[[ $# == 1 ]] || { echo 'Specify a new output directory'; exit 2; }
mkdir "$1"
out="$(cd "$1" && pwd)"
tmp="$(mktemp -d)"
trap 'rm -rf -- "$tmp"' EXIT
export GOTOOLCHAIN=local GOWORK=off GOMAXPROCS=1 GOMEMLIMIT=575MiB CGO_ENABLED=1 GOFLAGS="-p=1 -buildvcs=false -mod=readonly" TZ=UTC
unset SOFT_PLAN SOFT_OUT TEST_MYSQL_DSN TEST_POSTGRES_DSN
if [[ -n ${S1_ARCHIVE:-} ]]; then cp "$S1_ARCHIVE" "$tmp/src.tgz"; else
 curl -fsSL --retry 2 https://codeload.github.com/QuantumNous/new-api/tar.gz/refs/tags/v1.0.0-rc.53 -o "$tmp/src.tgz"
fi
(cd "$tmp"; echo '313db893ea5a43d42d155f765c466ac3b66a5d2e503fe550b1fbb67cae64304b  src.tgz' | sha256sum -c -; sha256sum src.tgz; go version) > "$out/environment.txt"
tar -xzf "$tmp/src.tgz" -C "$tmp"
cd "$tmp/new-api-1.0.0-rc.53/controller"
cp "$here/../inject.go.in" zz_inject_test.go
cp "$here/check.go.in" zz_check_test.go
patch -s -o zz_fixture_test.go "$here/../fixture.go.in" < "$here/fixture.patch"
sha256sum prefill_group.go zz_*_test.go >> "$out/environment.txt"
go test -c -o "$tmp/test" prefill_group.go zz_{check,fixture,inject}_test.go > "$out/build.log" 2>&1 || { tail -25 "$out/build.log"; exit 1; }
python3 "$here/score.py" "$out" "$tmp/test"
