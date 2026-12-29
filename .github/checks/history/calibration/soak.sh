#!/usr/bin/env bash
# Each invocation handles one Go version. Diagnostics never enter the eligibility decision.
set -euo pipefail
cd -P "$(dirname "$0")/.."
if [[ $# != 2 || ( $1 != full && $1 != smoke ) || $2 != /* || -e $2 || -L $2 ]]; then
  echo "usage: bash scripts/m53-soak.sh full|smoke NEW_ABSOLUTE_DIRECTORY" >&2
  exit 2
fi
out=$(realpath -m -- "$2")
[[ $out != "$PWD" && $out != "$PWD/"* && ! -e $out ]]
export PYTHONDONTWRITEBYTECODE=1 GOWORK=off GOTOOLCHAIN=local
mkdir -p "$out"
work=$(mktemp -d)
trap 'rm -rf -- "$work"' EXIT
python3 -B scripts/m53-test.py
python3 -B scripts/m53-session-test.py
python3 -B scripts/m53-check.py --git
bash scripts/m53-probe-test.sh
python3 -B scripts/m53-observer-test.py --live
python3 -B scripts/m53-observer-test.py --pool "$out/pool"
python3 -B scripts/m53-observer-test.py --replay "$out/pool"
if [[ $1 == full ]]; then
  bash scripts/m53-probe-test.sh bench | tee "$out/probe.log"
  python3 -B scripts/m53-observer-test.py --bench "$out/observer"
  python3 -B scripts/m53-observer-test.py --replay "$out/observer"
fi
bash scripts/m53-build.sh "$work/pair"
options=()
if [[ $1 == smoke ]]; then options+=(--smoke); fi
session() {
  python3 -B scripts/m53_session.py "$1" "$out/formal" --dist "$work/pair" "${options[@]}"
}
session calibration
session gate | tee "$out/gate.log"
if [[ $1 == smoke ]] || grep -Fxq 'M53 pair required' "$out/gate.log"; then
  session pair
  session screen | tee "$out/screen.log"
  if grep -Fxq 'M53 repeat required' "$out/screen.log"; then session repeat; fi
fi
session pack
session replay
if [[ $1 == full ]]; then
  python3 -B scripts/m53_session.py diagnostic "$out/diagnostic" --dist "$work/pair"
  python3 -B scripts/m53-diagnostic.py "$out/diagnostic" --reference "$out/formal" --write
  python3 -B scripts/m53-diagnostic.py "$out/diagnostic" --reference "$out/formal"
fi
python3 -B scripts/m53-verify.py "$out/formal" "${options[@]}"
