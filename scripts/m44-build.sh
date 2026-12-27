#!/usr/bin/env bash
# Use the same installed module and the very same executable for both arms.
set -euo pipefail
cd -P "$(dirname "$0")/.."
if [[ $# != 1 || $1 != /* || -e $1 || -L $1 ]]; then
  echo "usage: bash scripts/m44-build.sh NEW_ABSOLUTE_DIRECTORY" >&2
  exit 2
fi
out=$(realpath -m -- "$1")
[[ $out != "$PWD" && $out != "$PWD/"* && ! -e $out ]]
bash scripts/m42-build.sh "$out/plain" --m44
cp -R "$out/plain" "$out/detail"
cmp "$out/plain/service/app" "$out/detail/service/app"
echo "M44: identical binaries installed for plain and detail"
