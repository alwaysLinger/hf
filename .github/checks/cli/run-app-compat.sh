#!/usr/bin/env bash
# Keep the automatic check and the three-version data suite on the same baseline.
set -euo pipefail
cd "$(dirname "$0")/../../.."
base=10de0a0dfe7514deb86b77adf61aee9f32fefea8
git merge-base --is-ancestor "$base" HEAD
old=$(mktemp -d)
git worktree add --detach "$old" "$base"
trap 'git worktree remove "$old"' EXIT
GOWORK=off GOTOOLCHAIN=local go mod download
make test-app-compat HF_BASE="$old"
