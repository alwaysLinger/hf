#!/usr/bin/env bash
# Long acceptance and short live replay use the same binaries and injection sequence.
set -euo pipefail
if [[ $# -lt 2 || $# -gt 3 || ( $# == 3 && $3 != --m40 ) || ( $1 != full && $1 != smoke ) || $2 != /* || -e $2 ]]; then
  echo "usage: bash scripts/m39-soak.sh full|smoke NEW_ABSOLUTE_OUTPUT_DIRECTORY [--m40]" >&2
  exit 2
fi
cd -P "$(dirname "$0")/.."
work=$(mktemp -d)
trap 'rm -rf -- "$work"' EXIT
options=("${@:3}")
bash scripts/m39-build.sh "$work/dist" "${options[@]}"
python3 scripts/m39-run.py "$1" "$work/dist" "$2"
if [[ $1 == smoke ]]; then options+=(--smoke); fi
python3 scripts/m39-report.py "$2" "${options[@]}" --write
python3 scripts/m39-report.py "$2" "${options[@]}"
