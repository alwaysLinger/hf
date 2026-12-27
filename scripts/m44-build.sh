#!/usr/bin/env bash
# Use the same installed module and the very same executable for both arms.
set -euo pipefail
cd -P "$(dirname "$0")/.."
if [[ $# -lt 1 || $# -gt 2 || ( $# == 2 && $2 != --m45 ) || $1 != /* || -e $1 || -L $1 ]]; then
  echo "usage: bash scripts/m44-build.sh NEW_ABSOLUTE_DIRECTORY [--m45]" >&2
  exit 2
fi
out=$(realpath -m -- "$1")
[[ $out != "$PWD" && $out != "$PWD/"* && ! -e $out ]]
stage=${2:---m44}
bash scripts/m42-build.sh "$out/plain" "$stage"
cp -R "$out/plain" "$out/detail"
cmp "$out/plain/service/app" "$out/detail/service/app"
stage=${stage#--}
echo "${stage^}: identical binaries installed for plain and detail"
