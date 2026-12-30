#!/usr/bin/env bash
# Run explicitly against a reviewed, immutable hf-docs commit. No fetch or sibling discovery.
set -euo pipefail
if [[ $# != 2 || ! $2 =~ ^[a-f0-9]{40}$ ]]; then
  echo "usage: bash .github/checks/core/verify-handbook.sh HF_DOCS_REPOSITORY REVIEWED_FULL_SHA" >&2
  exit 2
fi
repo=$(cd "$1" && pwd -P)
cd "$(dirname "$0")/../../.."
[[ $(git -C "$repo" --no-replace-objects rev-parse --verify "$2^{commit}") == "$2" ]]
manual=$(mktemp -d)
trap 'rm -rf -- "$manual"' EXIT
git -C "$repo" --no-replace-objects archive "$2" | tar -x -C "$manual"
echo "Checking hf-docs $2 against HF $(git rev-parse HEAD)"
python3 -I "$manual/scripts/check-links.py" --framework "$PWD"
python3 -I "$manual/scripts/test_links.py"
python3 -B .github/checks/core/check-handbook.py "$manual"
python3 -B .github/checks/skills/skills-catalog.py --manual "$manual"
GOWORK=off GOTOOLCHAIN=local go test -count=1 -v -run '^(Example|TestCatalogName.*)$' ./components/database
GOWORK=off GOTOOLCHAIN=local go test -mod=readonly internal/acceptance/testdata/guide/outbox.go
bash .github/checks/core/check-guide.sh
bash .github/checks/skills/skills-scenarios.sh
