#!/usr/bin/env bash
# Calibration gates a fresh comparison. No candidate binaries are installed globally.
set -euo pipefail
cd -P "$(dirname "$0")/.."
if [[ $# != 2 || ( $1 != full && $1 != smoke ) || $2 != /* || -e $2 || -L $2 ]]; then
  echo "usage: bash scripts/m49-soak.sh full|smoke NEW_ABSOLUTE_DIRECTORY" >&2
  exit 2
fi
out=$(realpath -m -- "$2")
[[ $out != "$PWD" && $out != "$PWD/"* && ! -e $out ]]
export PYTHONDONTWRITEBYTECODE=1 GOWORK=off GOTOOLCHAIN=local
work=$(mktemp -d)
trap 'rm -rf -- "$work"' EXIT
options=()
calibration=(k{0..8})
if [[ $1 == smoke ]]; then
  options+=(--smoke)
  calibration=(k{0..2})
fi
python3 scripts/m49-negative.py
bash scripts/m44-build.sh "$work/pair" --m49
bash scripts/m47-socket-test.sh
python3 scripts/m49-watch-test.py --live
mkdir -p "$out"
run=(python3 scripts/m49-run.py "$1" "$work/pair" "$out/raw")
"${run[@]}" "${calibration[@]}"
python3 scripts/m49-report.py "$out/raw" "${options[@]}" --calibration
"${run[@]}" r0 r1
if [[ $1 == smoke ]]; then
  python3 scripts/m49-negative.py "$out/raw"
else
  python3 scripts/m49-report.py "$out/raw" --screen | tee "$work/check"
  if grep -Fxq 'M49: two additional independent pairs required' "$work/check"; then
    "${run[@]}" r2 r3 r4 r5
  fi
fi
python3 scripts/m49_archive.py pack "$out/raw" "$out/data"
python3 scripts/m49-report.py "$out" "${options[@]}" --write
python3 scripts/m49-report.py "$out" "${options[@]}"
