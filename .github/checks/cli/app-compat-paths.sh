#!/usr/bin/env bash
# Compare the push's previous tip or the PR's base against the checked-out
# merge. A shallow checkout may lack the base of a multi-commit push.
set -euo pipefail
base=${1:-}
if [[ $base =~ ^[0-9a-f]{40}$ ]] && git cat-file -e "$base^{commit}" 2>/dev/null &&
    git diff --no-renames --quiet "$base" HEAD -- . ':!archive/' ':!labs/' \
        ':!.github/checks/history/' ':!README.md' ':!CHANGELOG.md' ':!AGENTS.md'; then
    echo false
else
    echo true
fi
