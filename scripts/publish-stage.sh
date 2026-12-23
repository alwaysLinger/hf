#!/usr/bin/env bash
# Publish only a reviewed, explicitly staged, validated snapshot. Never force-push.
set -euo pipefail
cd "$(git rev-parse --show-toplevel)"
stage=${1:?usage: bash scripts/publish-stage.sh M5 "summary"}
summary=${2:?supply a short summary}
[[ "$stage" =~ ^[A-Za-z0-9._-]+$ ]] || exit 2
[[ $(git branch --show-current) == main ]] || { echo "Use the main branch"; exit 1; }
for option in '' --push;do
  case "$(git remote get-url $option --all origin)" in
    https://github.com/huangdijia/hyperf-go|https://github.com/huangdijia/hyperf-go.git|git@github.com:huangdijia/hyperf-go.git|ssh://git@github.com/huangdijia/hyperf-go.git) ;;
    *) echo "Check origin URL and push URL";exit 1;;
  esac
done
git fetch origin refs/heads/main
base=$(git rev-parse FETCH_HEAD)
[[ $(git rev-parse HEAD) == "$base" ]] || { echo 'Inspect local and remote changes before reconciling.'; exit 1; }
git diff --cached --quiet && { echo 'Stage the intended files first.'; exit 1; }
git diff --quiet || { echo 'Unstaged edits must be isolated first.'; exit 1; }
git diff --cached --stat
git diff --cached --check
snapshot=$(git write-tree)
tmp=$(mktemp -d)
trap 'rm -rf -- "$tmp"' EXIT
git archive "$snapshot" | tar -xf - -C "$tmp"
(cd "$tmp" && bash scripts/check.sh)
[[ $(git write-tree) == "$snapshot" && $(git rev-parse HEAD) == "$base" && $(git branch --show-current) == main ]]
git commit -m "$stage: $summary"
[[ $(git rev-parse HEAD^{tree}) == "$snapshot" && $(git rev-parse HEAD^) == "$base" ]]
git push origin HEAD:refs/heads/main
remote=$(git ls-remote --exit-code origin refs/heads/main | cut -f1)
[[ $(git rev-parse HEAD) == "$remote" ]]
echo "https://github.com/huangdijia/hyperf-go/commit/$remote"
if command -v gh >/dev/null && gh auth status >/dev/null 2>&1;then
  gh run list --repo huangdijia/hyperf-go --commit "$remote" --limit 5
fi
