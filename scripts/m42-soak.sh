#!/usr/bin/env bash
# Install the fixed runtime, keep an isolated deployment and verify raw observations.
set -euo pipefail
if [[ $# -lt 2 || $# -gt 3 || ( $# == 3 && ( $3 != --baseline || $1 != full ) ) || ( $1 != smoke && $1 != full ) || $2 != /* || -e $2 || -L $2 ]]; then
  echo "usage: bash scripts/m42-soak.sh full|smoke NEW_ABSOLUTE_DIRECTORY [--baseline]" >&2
  exit 2
fi
cd -P "$(dirname "$0")/.."
export GOWORK=off GOTOOLCHAIN=local PYTHONDONTWRITEBYTECODE=1
work=$(mktemp -d)
trap 'rm -rf -- "$work"' EXIT
options=("${@:3}")
if [[ $1 == smoke ]]; then options+=(--smoke); fi
bash scripts/m42-build.sh "$work/dist" "${@:3}"
python3 scripts/m42-run.py "$1" "$work/dist" "$2"
python3 scripts/m42-report.py "$2" "${options[@]}" --write
python3 scripts/m42-report.py "$2" "${options[@]}"
