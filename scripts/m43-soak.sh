#!/usr/bin/env bash
# Rebuild outside the repository. Never overwrite archived measurements.
set -euo pipefail
cd -P "$(dirname "$0")/.."
if [[ $# -lt 2 || $# -gt 3 || ( $# == 3 && $3 != --transport ) || ( $1 != smoke && $1 != full ) || $2 != /* || -e $2 || -L $2 ]]; then
  echo "usage: bash scripts/m43-soak.sh full|smoke NEW_ABSOLUTE_DIRECTORY [--transport]" >&2
  exit 2
fi
out=$(realpath -m -- "$2")
[[ $out != "$PWD" && $out != "$PWD/"* ]]
export GOWORK=off GOTOOLCHAIN=local PYTHONDONTWRITEBYTECODE=1
work=$(mktemp -d)
trap 'rm -rf -- "$work"' EXIT
options=("${@:3}")
if [[ $1 == smoke ]]; then options+=(--smoke); fi
bash scripts/m43-build.sh "$work/pair" "${@:3}"
python3 scripts/m43-run.py "$1" "$work/pair" "$out" "${@:3}"
python3 scripts/m43-report.py "$out" "${options[@]}" --write
python3 scripts/m43-report.py "$out" "${options[@]}"
if [[ $1 == smoke && $# == 2 ]]; then python3 scripts/m43-negative.py "$out"; fi
