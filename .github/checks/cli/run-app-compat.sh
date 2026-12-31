#!/usr/bin/env bash
# Check both the pre-provider module and upgrades from bundled starters.
set -euo pipefail
cd "$(dirname "$0")/../../.."
GOWORK=off GOTOOLCHAIN=local go mod download
for base in 10de0a0dfe7514deb86b77adf61aee9f32fefea8 8e0379e425c1a411c53c6b993849e15177df5672; do
    (
        git merge-base --is-ancestor "$base" HEAD
        old=$(mktemp -d)
        git worktree add --detach "$old" "$base"
        trap 'git worktree remove "$old"' EXIT
        make test-app-compat HF_BASE="$old"
    )
done
