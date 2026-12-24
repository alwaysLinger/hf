#!/usr/bin/env bash
# Run from the repository root with a clean M19 tree, never a moving branch.
set -euo pipefail
if [[ $# != 1 || ! -f "$1/go.mod" ]]; then
  echo 'usage: bash scripts/m20-api.sh PATH_TO_M19' >&2
  exit 2
fi
base=$(cd "$1" && pwd -P)
cd "$(dirname "$0")/.."
export GOWORK=off GOTOOLCHAIN=local
go version
go run -mod=readonly ./src/internal/apicheck -root "$base" -check plans/m19/api.txt
go run -mod=readonly ./src/internal/apicheck -base-root "$base"
