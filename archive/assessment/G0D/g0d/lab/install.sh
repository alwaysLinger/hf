#!/usr/bin/env bash
# go must be on PATH. Each invocation uses an empty GOMODCACHE. GOCACHE may be warm.
set -euo pipefail
cd "$(dirname "$0")/.."
tmp="$(mktemp -d)"
trap 'rm -rf -- "$tmp"' EXIT
export GOWORK=off GOTOOLCHAIN=local GOPROXY=off GOMODCACHE="$tmp/mod" GOPATH="$tmp/gopath" GOBIN="$tmp/bin" CGO_ENABLED=0
mkdir "$GOBIN" "$GOMODCACHE"
go version
for copy in first second;do
 cp -R product "$tmp/$copy"
 (
  cd "$tmp/$copy"
  go test -count=1 ./...
  go vet ./...
  go install -trimpath -buildvcs=false .
  [[ "$(go list -m all)" == example.org/hfdiff ]]
  [[ "$("$GOBIN/hfdiff" version)" == '0.1.0-alpha.1' ]]
  cp "$GOBIN/hfdiff" "$tmp/$copy.build"
  bash smoke.sh "$GOBIN/hfdiff"
 )
 rm "$GOBIN/hfdiff"
 [[ ! -e "$GOBIN/hfdiff" ]]
done
cmp "$tmp/first.build" "$tmp/second.build"
echo "Matching independent builds, bytes: $(wc -c <"$tmp/first.build")"
sha256sum "$tmp/first.build"|cut -d' ' -f1
count=$(find "$GOMODCACHE" -type f|wc -l)
echo "Downloaded module files: $count"
[[ "$count" == 0 ]]
echo 'Source install, eight examples, binary removal and re-install OK'
