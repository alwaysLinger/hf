#!/usr/bin/env bash
set -euo pipefail
umask 077
here=$(cd "$(dirname "$0")" && pwd)
[[ $# == 1 ]] || { echo 'usage: bash run.sh NEW_DIRECTORY'; exit 2; }
mkdir "$1"
out=$(cd "$1" && pwd)
tmp=$(mktemp -d)
trap 'rm -rf -- "$tmp"' EXIT
export GOWORK=off GOMAXPROCS=1 GOMEMLIMIT=710MiB CGO_ENABLED=1 GOFLAGS="-p=1 -buildvcs=false -mod=readonly" TZ=UTC
unset TEST_MYSQL_DSN TEST_POSTGRES_DSN
go version >"$out/environment.txt"
python3 --version >>"$out/environment.txt"
run_host() (
 local app=$1 owner=$2 tag=$3 digest=$4 archive=$5
 if [[ -n $archive ]]; then cp "$archive" "$tmp/$app.tgz"
 else curl -fsSL --retry 2 "https://codeload.github.com/$owner/tar.gz/refs/tags/$tag" -o "$tmp/$app.tgz"; fi
 (cd "$tmp"; echo "$digest  $app.tgz" | sha256sum -c -)
 echo "$digest  $owner@$tag" >> "$out/environment.txt"
 tar -xzf "$tmp/$app.tgz" -C "$tmp"
 local -a src
 if [[ $app == gotify ]]; then
  cd "$tmp/server-3.2.0"
  pkg=api; src=(message.go internalutil.go errorHandling.go)
  seed=./database; expected=TestDatabaseSuite/TestGetMessagesSince
 else
  cd "$tmp/new-api-1.0.0-rc.53"
  pkg=controller; src=(prefill_group.go)
  seed=./model; expected=TestMigratePrefillGroupUniquenessSQLite
 fi
 tree(){ python3 "$here/tree.py" "$PWD" "$out/$app-tree.json" "$1" "$expected"; }
 regression(){
  local run="^${expected//\//\$\/\^}\$"
  go test -count=1 -v -run "$run" "$seed" > "$out/$app-$1.log" 2>&1 || { tail -25 "$out/$app-$1.log"; exit 1; }
  grep -qF -- "--- PASS: $expected" "$out/$app-$1.log"
 }
 tree before
 regression before
 if [[ $app == gotify ]]; then
  cp "$here/inject.go.in" plugin/zz_cross_inject.go
 else
  cp controller/prefill_group.go "$tmp/original.go"
 fi
 for phase in plain wrapped removed; do
  echo "$app $phase"
  files=("${src[@]}" zz_cross_record_test.go zz_cross_entry_test.go)
  sed "s/^package target$/package $pkg/" "$here/record.go.in" > "$pkg/zz_cross_record_test.go"
  cp "$here/$app.go.in" "$pkg/zz_cross_entry_test.go"
  if [[ $phase == wrapped ]]; then
   sed "s/^package target$/package $pkg/" "$here/watch.go.in" > "$pkg/zz_cross_watch.go"
   files+=(zz_cross_watch.go)
   if [[ $app == gotify ]]; then
    cp "$here/store.go.in" "$pkg/zz_cross_store.go"
    files+=(zz_cross_store.go)
    sed -i 's/store := db.GormDatabase/store := \&observedStore{db.GormDatabase, watch(db.CreateMessage, note)}/' "$pkg/zz_cross_entry_test.go"
   else
    sed -i 's/model.DeletePrefillGroupByID(id)/deleteEntry(id)/' controller/prefill_group.go
    printf '\nvar deleteEntry = watch(model.DeletePrefillGroupByID, note)\n' >> "$pkg/zz_cross_entry_test.go"
   fi
   diff -u --label original --label wrapped "$here/$app.go.in" "$pkg/zz_cross_entry_test.go" > "$out/$app-entry.diff" || [[ $? == 1 ]]
   if [[ $app == newapi ]]; then
    diff -u --label controller/prefill_group.go --label wrapped "$tmp/original.go" controller/prefill_group.go > "$out/newapi-controller.diff" || [[ $? == 1 ]]
   fi
  elif [[ $app == newapi ]]; then
   sed -i 's/deleteEntry(2)/model.DeletePrefillGroupByID(2)/' "$pkg/zz_cross_entry_test.go"
  fi
  tree "$phase"
  (cd "$pkg"; HF_OUT="$out/$app-$phase.json" go test -v -count=1 -timeout=60s -run '^TestCrossEntry$' "${files[@]}") > "$out/$app-$phase.log" 2>&1 || { cat "$out/$app-$phase.log"; exit 1; }
  rm -f "$pkg"/zz_cross*.go
  if [[ $app == newapi ]]; then cp "$tmp/original.go" controller/prefill_group.go; fi
 done
 if [[ $app == gotify ]]; then rm plugin/zz_cross_inject.go; fi
 regression after
 tree after
)
run_host gotify gotify/server v3.2.0 01ea264aac7ac98f527a9417e14eb86eac37a20ec4835e1fed5f3ecdd7650aa0 "${S2_ARCHIVE:-}"
run_host newapi QuantumNous/new-api v1.0.0-rc.53 313db893ea5a43d42d155f765c466ac3b66a5d2e503fe550b1fbb67cae64304b "${S1_ARCHIVE:-}"
python3 "$here/verify.py" "$out"
