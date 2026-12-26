#!/usr/bin/env bash
# Keep the app outside the checkout. Full runs use a per-version output directory.
set -euo pipefail
if [[ $# != 2 || ( $1 != smoke && $1 != full ) || $2 != /* || -e $2 || -L $2 ]]; then
  echo "usage: bash scripts/m41-soak.sh full|smoke NEW_ABSOLUTE_DIRECTORY" >&2
  exit 2
fi
cd -P "$(dirname "$0")/.."
export GOWORK=off GOTOOLCHAIN=local PYTHONDONTWRITEBYTECODE=1
work=$(mktemp -d)
trap 'rm -rf -- "$work"' EXIT
options=()
if [[ $1 == smoke ]]; then
  options+=(--smoke)
elif [[ $(basename "$2") != "$(go env GOVERSION)" ]]; then
  echo "full output directory must end with the Go toolchain name" >&2
  exit 2
fi
bash scripts/m41-build.sh "$work/dist"
python3 scripts/m41-run.py "$1" "$work/dist" "$2"
python3 scripts/m41-report.py "$2" "${options[@]}" --write
python3 scripts/m41-report.py "$2" "${options[@]}"
