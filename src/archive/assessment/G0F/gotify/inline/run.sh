#!/usr/bin/env bash
set -euo pipefail
export GOTOOLCHAIN=local GOWORK=off GOMAXPROCS=1 CGO_ENABLED=1 GOFLAGS="-buildvcs=false -p=1 -mod=readonly" TZ=UTC
unset TEST_MYSQL_DSN TEST_POSTGRES_DSN HF_OUT
here=$(cd "$(dirname "$0")" && pwd)
mkdir -- "$1"
out=$(cd "$1" && pwd)
tmp=$(mktemp -d)
trap 'rm -rf -- "$tmp"' EXIT
cd "$here"
if [[ -n ${S2_ARCHIVE:-} ]]; then cp "$S2_ARCHIVE" "$tmp/src.tgz"
else curl -fsSL --retry 2 https://codeload.github.com/gotify/server/tar.gz/refs/tags/v3.2.0 -o "$tmp/src.tgz";fi
(cd "$tmp"; echo "01ea264aac7ac98f527a9417e14eb86eac37a20ec4835e1fed5f3ecdd7650aa0  src.tgz" | sha256sum -c -)
tar -xzf "$tmp/src.tgz" -C "$tmp"
src="$tmp/server-3.2.0"
go version > "$out/go.txt"
cp "$src/plugin/manager.go" "$tmp/upstream.go"
cp ../bridge.go.in "$src/plugin/zz_probe.go"
cp ../fault.go.in "$src/api/zz_fault_test.go"
cp check.go.in "$src/api/zz_check_test.go"
sed '/func export(/,$d; /"encoding\/json"/d; /"os"/d; /"path\/filepath"/d' ../capture.go.in > "$src/api/zz_capture_test.go"
sed '/export(t, "http"/c\	check(t, calls, rows)
     /export(t, "rows"/d' ../scenario.go.in > "$src/api/zz_scenario_test.go"
(cd "$src/api";sha256sum zz_*_test.go ../plugin/zz_probe.go > "$out/inputs.sha256")
for phase in original guard skip; do
 echo "compiling $phase"
 python3 ../patch.py "$phase" "$tmp/upstream.go" "$src/plugin/manager.go"
 (cd "$src/api";go test -c -o "$tmp/$phase" message.go internalutil.go errorHandling.go zz_capture_test.go zz_scenario_test.go zz_fault_test.go zz_check_test.go)
done
printf 'id\tprogram\texit\n' > "$out/results.tsv"
for id in $(python3 -c 'import json;print(*[r["id"] for r in json.load(open("../plan.json"))])'); do
 phase=guard
 if [[ $id == original || $id == skip ]];then phase="$id";fi
 rc=0
 (cd "$src/api"; HF_CASE="$id" "$tmp/$phase" -test.run='^TestProbe$' -test.timeout=20s -test.v) > "$out/$id.log" 2>&1 || rc=$?
 printf '%s\t%s\t%s\n' "$id" "$phase" "$rc" >> "$out/results.tsv"
done
python3 verify.py "$out"
