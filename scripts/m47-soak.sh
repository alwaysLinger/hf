#!/usr/bin/env bash
# Run fresh defaults on one host. The output is portable and replayable offline.
set -euo pipefail
cd -P "$(dirname "$0")/.."
if [[ $# != 2 || ( $1 != full && $1 != smoke ) || $2 != /* || -e $2 || -L $2 ]]; then
  echo "usage: bash scripts/m47-soak.sh full|smoke NEW_ABSOLUTE_DIRECTORY" >&2
  exit 2
fi
out=$(realpath -m -- "$2")
[[ $out != "$PWD" && $out != "$PWD/"* && ! -e $out ]]
export PYTHONDONTWRITEBYTECODE=1 GOWORK=off GOTOOLCHAIN=local
work=$(mktemp -d)
trap 'rm -rf -- "$work"' EXIT
options=()
if [[ $1 == smoke ]]; then options+=(--smoke); fi
bash scripts/m44-build.sh "$work/pair" --m47
bash scripts/m47-socket-test.sh
python3 scripts/m45-redis-test.py --live
python3 scripts/m46-queues-test.py --live
python3 scripts/m47-run.py "$1" "$work/pair" "$work/raw"
if [[ $1 == smoke ]]; then python3 scripts/m47-negative.py "$work/raw"; fi
mkdir -p "$out"
python3 scripts/m47_archive.py pack "$work/raw" "$out/data"
python3 scripts/m47-report.py "$out" "${options[@]}" --write
python3 scripts/m47-report.py "$out" "${options[@]}"
