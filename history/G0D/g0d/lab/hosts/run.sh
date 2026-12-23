#!/usr/bin/env bash
set -euo pipefail
umask 077
here=$(cd "$(dirname "$0")" && pwd)
[[ $# -eq 1 ]] || { echo "usage: bash run.sh NEW_DIRECTORY" >&2; exit 2; }
mkdir "$1"
out=$(cd "$1" && pwd)
tmp=$(mktemp -d)
trap 'rm -rf -- "$tmp"' EXIT
export GOWORK=off GOMAXPROCS=1 GOMEMLIMIT=710MiB CGO_ENABLED=1 GOFLAGS="-p=1 -buildvcs=false -mod=readonly" TZ=UTC
unset TEST_MYSQL_DSN TEST_POSTGRES_DSN
(cd "$here"; sha256sum -c plan.sha256)
go version > "$out/environment.txt"
python3 --version >>"$out/environment.txt"
run_host() (
  local id=$1 owner=$2 tag=$3 digest=$4 archive=$5
  local name pkg seed expected package
  local -a original
  if [[ $id == newapi ]]; then
    name=new-api-1.0.0-rc.53; pkg=controller; package=controller
    seed=./model; expected=TestMigratePrefillGroupUniquenessSQLite
    original=(prefill_group.go)
  else
    name=server-3.2.0; pkg=api; package=api
    seed=./database; expected=TestDatabaseSuite/TestGetMessagesSince
    original=(message.go internalutil.go errorHandling.go)
  fi
  if [[ -n $archive ]]; then cp "$archive" "$tmp/$id.tgz"
  else curl -fsSL --retry 2 "https://codeload.github.com/$owner/tar.gz/refs/tags/$tag" -o "$tmp/$id.tgz"; fi
  (cd "$tmp"; echo "$digest  $id.tgz" | sha256sum -c -)
  echo "$digest  $owner@$tag" >>"$out/environment.txt"
  tar -xzf "$tmp/$id.tgz" -C "$tmp"
  cd "$tmp/$name"
  local fixture="$out/$id-tree.json"
  tree() { python3 "$here/tree.py" "$PWD" "$fixture" "$1" "$pkg" "$expected"; }
  regression() {
    local run="^${expected//\//\$\/\^}\$"
    go test -count=1 -v -run "$run" "$seed" >"$out/$id-$1.log" 2>&1 || { tail -40 "$out/$id-$1.log";exit 1; }
    grep -qF -- "--- PASS: $expected" "$out/$id-$1.log"
  }
  tree before
  regression before
  local probe=zz_hfd_capture_test.go recorder=zz_hfd_record_test.go
  [[ ! -e "$pkg/$probe" && ! -e "$pkg/$recorder" ]]
  cp "$here/$id.go.in" "$pkg/$probe"
  sed "s/^package adapter$/package $package/" "$here/common.go.in" > "$pkg/$recorder"
  tree mounted
  (
    cd "$pkg"
    go test -c -o "$tmp/$id.test" "${original[@]}" "$probe" "$recorder"
    for run in a b drift; do
      HF_OUT="$out/$id-$run.json" HF_SCENARIO=$run "$tmp/$id.test" -test.v -test.run '^TestHFDCapture$' -test.timeout=60s >"$out/$id-$run.log" 2>&1 || {
        cat "$out/$id-$run.log";exit 1; }
    done
    rm "$probe" "$recorder"
  )
  regression after
  tree after
)
run_host newapi QuantumNous/new-api v1.0.0-rc.53 313db893ea5a43d42d155f765c466ac3b66a5d2e503fe550b1fbb67cae64304b "${S1_ARCHIVE:-}"
run_host gotify gotify/server v3.2.0 01ea264aac7ac98f527a9417e14eb86eac37a20ec4835e1fed5f3ecdd7650aa0 "${S2_ARCHIVE:-}"
python3 "$here/verify.py" "$out"
