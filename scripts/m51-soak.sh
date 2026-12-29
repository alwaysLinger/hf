#!/usr/bin/env bash
# Run one toolchain, keeping blocked calibrations for replay.
set -euo pipefail
cd -P "$(dirname "$0")/.."
if [[ $# != 2 || ( $1 != full && $1 != smoke ) || $2 != /* || -e $2 || -L $2 ]]; then
  echo "usage: bash scripts/m51-soak.sh full|smoke NEW_ABSOLUTE_DIRECTORY" >&2
  exit 2
fi
out=$(realpath -m -- "$2")
[[ $out != "$PWD" && $out != "$PWD/"* && ! -e $out ]]
export PYTHONDONTWRITEBYTECODE=1 GOWORK=off GOTOOLCHAIN=local
work=$(mktemp -d)
trap 'rm -rf -- "$work"' EXIT
options=()
if [[ $1 == smoke ]]; then options+=(--smoke); fi
bash scripts/m51-handoff-test.sh
python3 scripts/m51-observer-test.py --live
python3 scripts/m51-test.py
python3 scripts/m51-archive-test.py
bash scripts/m44-build.sh "$work/pair" --m51
run=(python3 scripts/m51-run.py "$1" "$work/pair" "$out/raw")
report=(python3 scripts/m51_report.py "$out/raw" "${options[@]}")
"${run[@]}" calibration
"${report[@]}" --stage calibration | tee "$work/gate"
if [[ $1 == smoke ]] || grep -Fxq 'M51 pair required' "$work/gate"; then
  "${run[@]}" pair
  "${report[@]}" --stage screen | tee "$work/pair.log"
  if grep -Fxq 'M51 repeat required' "$work/pair.log"; then
    "${run[@]}" repeat
  fi
fi
if [[ $1 == smoke ]]; then python3 scripts/m51-negative.py "$out/raw"; fi
python3 scripts/m51_archive.py pack "$out/raw" "$out/data"
python3 scripts/m51_report.py "$out" "${options[@]}" --write
python3 scripts/m51_report.py "$out" "${options[@]}"
