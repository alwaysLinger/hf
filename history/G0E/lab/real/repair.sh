#!/usr/bin/env bash
set -euo pipefail
umask 077
here=$(cd "$(dirname "$0")" && pwd)
[[ $# == 1 ]] || { echo 'usage: bash repair.sh NEW_DIRECTORY'; exit 2; }
mkdir "$1"
out=$(cd "$1" && pwd)
tmp=$(mktemp -d)
trap 'rm -rf -- "$tmp"' EXIT
export GOWORK=off GOMAXPROCS=1 GOMEMLIMIT=710MiB CGO_ENABLED=1 GOFLAGS="-p=1 -buildvcs=false -mod=readonly" TZ=UTC
unset TEST_MYSQL_DSN TEST_POSTGRES_DSN
if [[ -n ${S2_ARCHIVE:-} ]]; then cp "$S2_ARCHIVE" "$tmp/server.tgz"
else curl -fsSL --retry 2 https://codeload.github.com/gotify/server/tar.gz/refs/tags/v3.2.0 -o "$tmp/server.tgz";fi
(cd "$tmp"; echo "01ea264aac7ac98f527a9417e14eb86eac37a20ec4835e1fed5f3ecdd7650aa0  server.tgz" | sha256sum -c -)
go version >"$out/environment.txt"
for phase in original guard; do
 mkdir "$tmp/$phase"
 tar -xzf "$tmp/server.tgz" -C "$tmp/$phase"
 (
  cd "$tmp/$phase/server-3.2.0"
  cp "$here/inject.go.in" plugin/zz_cross_inject.go
  if [[ $phase == guard ]]; then
   python3 - <<'PY'
from pathlib import Path
p=Path('plugin/manager.go')
s=p.read_text()
old='\t\t\tdb.CreateMessage(internalMsg)\n'
new='''\t\t\tif err := db.CreateMessage(internalMsg); err != nil {
\t\t\t\tlog.Error().Err(err).Msg("plugin message persistence failed")
\t\t\t\tcontinue
\t\t\t}
'''
if s.count(old)!=1:raise SystemExit("upstream changed")
p.write_text(s.replace(old,new))
PY
   diff -u --label original/plugin/manager.go --label guard/plugin/manager.go "$tmp/original/server-3.2.0/plugin/manager.go" plugin/manager.go > "$out/guard.diff" || [[ $? == 1 ]]
  fi
  cd api
  cp "$here/repair.go.in" zz_check_test.go
  cp "$here/store.go.in" zz_store.go
  sed 's/^package target$/package api/' "$here/watch.go.in" > zz_watch.go
  sed 's/^package target$/package api/' "$here/record.go.in" > zz_record_test.go
  HF_PATCH="$phase" HF_OUT="$out/$phase.json" go test -v -count=1 -timeout=30s -run '^TestRecoverableWrite$' zz_store.go zz_watch.go zz_record_test.go zz_check_test.go >"$out/$phase.log" 2>&1 || { cat "$out/$phase.log";exit 1; }
 )
done
python3 "$here/verify-repair.py" "$out"
