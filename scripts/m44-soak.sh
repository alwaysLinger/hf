#!/usr/bin/env bash
# Build a single independent service. Never write to the tracked evidence.
set -euo pipefail
cd -P "$(dirname "$0")/.."
if [[ $# != 2 || ( $1 != smoke && $1 != full ) || $2 != /* || -e $2 || -L $2 ]]; then
  echo "usage: bash scripts/m44-soak.sh full|smoke NEW_ABSOLUTE_DIRECTORY" >&2
  exit 2
fi
out=$(realpath -m -- "$2")
[[ $out != "$PWD" && $out != "$PWD/"* && ! -e $out ]]
export GOWORK=off GOTOOLCHAIN=local PYTHONDONTWRITEBYTECODE=1
work=$(mktemp -d)
trap 'rm -rf -- "$work"' EXIT
options=()
if [[ $1 == smoke ]]; then options+=(--smoke); fi
bash scripts/m44-build.sh "$work/pair"
python3 scripts/m44-calibrate.py "$work/pair" "$work/calibration.json"
python3 scripts/m44-run.py "$1" "$work/pair" "$out"
cp "$work/calibration.json" "$out/"
python3 scripts/m44-report.py "$out" "${options[@]}" --write
python3 scripts/m44-report.py "$out" "${options[@]}"
if [[ $1 == smoke ]]; then
  python3 scripts/m44-negative.py "$out"
fi
