#!/usr/bin/env bash
# Use the same installed module and the very same executable for both arms.
set -euo pipefail
cd -P "$(dirname "$0")/.."
if [[ $# -lt 1 || $# -gt 2 || ( $# == 2 && $2 != --m45 && $2 != --m46 && $2 != --m47 && $2 != --m48 && $2 != --m49 && $2 != --m51 ) || $1 != /* || -e $1 || -L $1 ]]; then
  echo "usage: bash scripts/m44-build.sh NEW_ABSOLUTE_DIRECTORY [--m45|--m46|--m47|--m48|--m49|--m51]" >&2
  exit 2
fi
out=$(realpath -m -- "$1")
[[ $out != "$PWD" && $out != "$PWD/"* && ! -e $out ]]
stage=${2:---m44}
a=plain
b=detail
if [[ $stage == --m46 ]]; then
  a=stock
  b=keep
elif [[ $stage == --m47 || $stage == --m48 || $stage == --m49 || $stage == --m51 ]]; then
  a=detail
  b=stock
fi
bash scripts/m42-build.sh "$out/$a" "$stage"
cp -R "$out/$a" "$out/$b"
cmp "$out/$a/service/app" "$out/$b/service/app"
stage=${stage#--}
echo "${stage^}: identical binaries installed for $a and $b"
