#!/usr/bin/env bash
# Rebuild a historical experiment from a verified detached checkout. Never
# launch a formal trial. Use a full clone, Docker, and an isolated Linux host.
set -euo pipefail
cd -P "$(dirname "$0")/../../.."
if [[ $# != 2 || $2 != /* || -e $2 || -L $2 ]]; then
  echo "usage: bash .github/checks/history/history-smoke.sh SUITE NEW_ABSOLUTE_DIRECTORY" >&2
  exit 2
fi
out=$(realpath -m -- "$2")
[[ $out != "$PWD" && $out != "$PWD/"* ]]
case "$1" in
  restart|candidate|partitions|pool-upgrade|paired-install|scheduling|sql-timing|connections|sockets|startup|recovery|queue-observer|handoff|calibration) ;;
  *) echo "unknown historical suite: $1" >&2; exit 2 ;;
esac

mkdir -- "$out"
if [[ $1 == calibration ]]; then
  # The observer is a measured overlay, not part of the historical snapshot.
  work=$(mktemp -d)
  trap 'rm -rf -- "$work"' EXIT
  python3 -B .github/checks/history/prepare-calibration.py --build "$work/source"
  (
    checks=$PWD/.github/checks/history/calibration
    cd "$work/source"
    export GOTOOLCHAIN=local PYTHONDONTWRITEBYTECODE=1 GOFLAGS=-race GORACE=atexit_sleep_ms=0
    bash scripts/m53-soak.sh smoke "$out/calibration"
    # The pinned input set remains unchanged. Check the two independent
    # analyses against it and only run short, probe-disabled pairs in CI.
    export PYTHONPATH="$PWD/scripts"
    python3 -B "$checks/sustained-test.py"
    python3 -B "$checks/sustained-report-test.py"
    python3 -B "$checks/sampler-test.py"
    python3 -B "$checks/sampling-gate-test.py"
    python3 -B "$checks/matched.py" "$PWD" "$work/unbuffered"
    PYTHONPATH="$work/unbuffered/scripts" python3 -B "$checks/matched-test.py"
    python3 -B "$checks/matched.py" "$PWD" "$work/matched" --buffered
    PYTHONPATH="$work/matched/scripts" python3 -B "$checks/matched-test.py"
    python3 -B "$checks/counter-test.py" "$work/matched/scripts/m51_observer.py"
    bash scripts/m53-build.sh "$work/quiet"
    python3 -B "$checks/sustained.py" pair "$out/quiet" --smoke --dist "$work/quiet"
    python3 -B "$checks/sustained.py" replay "$out/quiet" --smoke
  )
  exit 0
fi
python3 -B .github/checks/history/replay-history.py --verify-only --worktree "$out/source"
repo=$PWD
trap 'git -C "$repo" worktree remove "$out/source"' EXIT
cd "$out/source"
export GOTOOLCHAIN=local PYTHONDONTWRITEBYTECODE=1

# Keep race flags scoped to the workload. Package reproductions compare
# independent builds and must use their original compiler flags.
smoke() {
  local script=$1 directory=$2
  shift 2
  GOFLAGS=-race GORACE=atexit_sleep_ms=0 bash "scripts/$script" smoke "$out/$directory" "$@"
}

case "$1" in
  restart)
    python3 scripts/m39-report.py "plans/m39/evidence/$(go env GOVERSION)"
    smoke m39-soak.sh restart
    ;;
  candidate)
    bash scripts/m40-candidate.sh contracts
    smoke m39-soak.sh candidate --m40
    ;;
  partitions)
    mkdir "$out/baseline"
    git archive 24295d040ecec190323796abc43b4f1e36a3fcf1 | tar -x -C "$out/baseline"
    GOWORK=off go run -mod=readonly ./src/internal/apicheck -base-root "$out/baseline" -check plans/api.txt
    smoke m41-soak.sh partitions
    ;;
  pool-upgrade)
    bash scripts/m42-contracts.sh
    bash scripts/m42-dials.sh
    python3 -B scripts/m42-package.py live
    smoke m42-soak.sh pool-upgrade
    ;;
  paired-install)
    python3 -B scripts/m43-package.py live
    smoke m43-soak.sh paired-install
    smoke m43-soak.sh transport --transport
    ;;
  scheduling|sql-timing|connections)
    case "$1" in
      scheduling) baseline=fb22606a9d00a9f6f50f6f23e05e1d0c37bd5803; script=m44-soak.sh ;;
      sql-timing) baseline=339ebe819019cee9c9be518d11b87c1e6236a6e0; script=m45-soak.sh ;;
      connections) baseline=64343d42ab6d39fda28ddfbb2ad718ade1e48906; script=m46-soak.sh ;;
    esac
    git merge-base --is-ancestor "$baseline" HEAD
    git diff --exit-code 2b3e2cd19e3fcaab91660e4b943ebb491d72ea48 "$baseline" -- go.mod go.sum src ':!src/fixtures'
    smoke "$script" "$1"
    ;;
  sockets)
    baseline=4e35ff074d1929ea9fba39fc8b03687b619650a2
    git merge-base --is-ancestor "$baseline" HEAD
    git diff --exit-code "$baseline" 81f418370822216feb2984bc22a88c6a1b1cfc18 -- go.mod go.sum src ':!src/fixtures'
    smoke m47-soak.sh sockets
    ;;
  startup)
    baseline=9145c0dbd9424ee285bd251b8c8c71e1839eff68
    git merge-base --is-ancestor "$baseline" HEAD
    git diff --exit-code "$baseline" 4c15648cc1288302a6bd15242fccfe963307b327 -- go.mod go.sum src
    if [[ $(go env GOVERSION) == go1.26.12 ]]; then
      (cd plans && GOWORK=off go mod tidy -diff)
    fi
    smoke m48-soak.sh startup
    ;;
  recovery)
    git merge-base --is-ancestor 09b2d8b8db6828e401c9d750ca99815506fd19df HEAD
    smoke m49-soak.sh recovery
    ;;
  queue-observer)
    git merge-base --is-ancestor c3fa072aa933ee7a22131a5874b6473ed572ced8 HEAD
    python3 -B scripts/m50-probe-test.py --live
    python3 -B scripts/m50-run.py smoke "$out/observer"
    python3 -B scripts/m50-check.py --smoke "$out/observer"
    ;;
  handoff)
    git merge-base --is-ancestor 2a705c3302e79f3d305be54c7dea1d2d983e3dbe HEAD
    smoke m51-soak.sh handoff
    ;;
esac
