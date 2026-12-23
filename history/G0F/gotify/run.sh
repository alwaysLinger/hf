#!/usr/bin/env bash
set -euo pipefail
export GOTOOLCHAIN=local GOWORK=off GOMAXPROCS=1 CGO_ENABLED=1 GOFLAGS="-buildvcs=false -p=1 -mod=readonly" TZ=UTC
unset TEST_MYSQL_DSN TEST_POSTGRES_DSN
here=$(cd "$(dirname "$0")" && pwd)
mkdir -- "$1"
out=$(cd "$1" && pwd)
tmp=$(mktemp -d)
trap 'rm -rf -- "$tmp"' EXIT
cd "$here"
sha256sum -c freeze.sha256 inputs.sha256
if [[ -n ${S2_ARCHIVE:-} ]]; then cp "$S2_ARCHIVE" "$tmp/src.tgz"
else curl -fsSL --retry 2 https://codeload.github.com/gotify/server/tar.gz/refs/tags/v3.2.0 -o "$tmp/src.tgz";fi
(cd "$tmp"; echo "01ea264aac7ac98f527a9417e14eb86eac37a20ec4835e1fed5f3ecdd7650aa0  src.tgz" | sha256sum -c -)
tar -xzf "$tmp/src.tgz" -C "$tmp"
src="$tmp/server-3.2.0"
mkdir "$out/cases" "$out/raw"
{
 go version
 go env GOOS GOARCH CGO_ENABLED
 sha256sum "$tmp/src.tgz" "$src"/{go.mod,go.sum,api/message.go,plugin/manager.go} |sed "s|$tmp/||"
} > "$out/raw/environment.txt"
cp "$src/plugin/manager.go" "$tmp/upstream.go"
cp bridge.go.in "$src/plugin/zz_probe.go"
for f in capture scenario fault; do cp "$f.go.in" "$src/api/zz_${f}_test.go";done
for phase in original guard skip; do
 echo "compiling $phase"
 python3 patch.py "$phase" "$tmp/upstream.go" "$src/plugin/manager.go"
 if [[ "$phase" != original ]];then
  diff -u --label original/plugin/manager.go --label "$phase/plugin/manager.go" "$tmp/upstream.go" "$src/plugin/manager.go" > "$out/raw/$phase.diff" || [[ $? == 1 ]]
 fi
 (cd "$src/api";go test -c -o "$tmp/$phase" message.go internalutil.go errorHandling.go zz_capture_test.go zz_scenario_test.go zz_fault_test.go)
done
for id in $(python3 -c 'import json;print(*[r["id"] for r in json.load(open("plan.json"))])'); do
 phase=guard
 if [[ $id == original || $id == skip ]];then phase="$id";fi
 echo "$id on $phase"
 for attempt in first repeat;do
  dest="$out/cases/$id"
  if [[ $attempt == repeat ]];then dest="$tmp/repeat-$id";fi
  mkdir "$dest"
  log="$out/raw/$id.$attempt.log"
  (cd "$src/api"; HF_CASE="$id" HF_OUT="$dest" "$tmp/$phase" -test.run='^TestProbe$' -test.timeout=20s -test.v) > "$log" 2>&1 || { cat "$log";exit 1; }
  grep -q 'barrier=received' "$log"
 done
 diff -r "$out/cases/$id" "$tmp/repeat-$id"
done
python3 verify.py "$out"
