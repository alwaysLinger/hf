#!/usr/bin/env bash
set -euo pipefail
: "${HYPERF_PHP_HOME:?set M3 runtime home}"
export JOB_LAB=${JOB_LAB:-$HOME/.cache/m4-jobs}
out=$(realpath -m "${1:?new evidence directory}")
mkdir -p "$JOB_LAB"
mkdir "$out"
cd "$JOB_LAB"
fetch(){
  if [ ! -f "$1" ]; then curl -fsSL --retry 2 --max-time 120 "$2" -o "$1"; fi
  printf '%s  %s\n' "$3" "$1" | sha256sum -c -
}
fetch 6.1.3.tar.xz https://github.com/swoole/swoole-cli/releases/download/v6.1.3.0/swoole-cli-v6.1.3-linux-x64.tar.xz 49bb0cf704ad9ea87bf1dfa0ecf5e905693f583928bf76164febb61fc8a0e0e6
fetch serializer.tar.gz https://codeload.github.com/symfony/serializer/tar.gz/refs/tags/v7.4.0 db1084503a1e9417b0c5dbd1343d2e73b4fd22479bce7448ae6ba177df862559
mkdir -p 6.1.3
tar xf 6.1.3.tar.xz -C 6.1.3
tar xf serializer.tar.gz
cd - >/dev/null
cd "$(dirname "$0")"
export GOWORK=off GOTOOLCHAIN=local
go vet ./...
tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT
go build -race -o "$tmp/gojob" .
python3 check.py "$out" "$tmp"
