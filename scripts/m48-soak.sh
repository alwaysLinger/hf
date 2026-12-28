#!/usr/bin/env bash
# Separate calibration, warm-up traffic, and paired primary windows.
set -euo pipefail
cd -P "$(dirname "$0")/.."
if [[ $# != 2 || ( $1 != full && $1 != smoke ) || $2 != /* || -e $2 || -L $2 ]]; then
  echo "usage: bash scripts/m48-soak.sh full|smoke NEW_ABSOLUTE_DIRECTORY" >&2
  exit 2
fi
out=$(realpath -m -- "$2")
[[ $out != "$PWD" && $out != "$PWD/"* && ! -e $out ]]
export PYTHONDONTWRITEBYTECODE=1 GOWORK=off GOTOOLCHAIN=local
work=$(mktemp -d)
trap 'rm -rf -- "$work"' EXIT
options=()
if [[ $1 == smoke ]]; then options+=(--smoke); fi
bash scripts/m44-build.sh "$work/pair" --m48
bash scripts/m47-socket-test.sh
python3 scripts/m48-watch-test.py --live
mkdir -p "$out"
python3 scripts/m48-run.py "$1" "$work/pair" "$out/raw"
if [[ $1 == smoke ]]; then python3 scripts/m48-negative.py "$out/raw"; fi
python3 scripts/m47_archive.py pack "$out/raw" "$out/data" --m48
python3 scripts/m48-report.py "$out" "${options[@]}" --write
python3 scripts/m48-report.py "$out" "${options[@]}"
