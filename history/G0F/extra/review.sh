#!/usr/bin/env bash
# review.sh HFDIFF REVIEW_BINARY RULES EXPECT ACTUAL
set -eu
[[ $# == 5 ]] || exit 2
dir=$(cd "$(dirname "$0")" && pwd)
rc=0
bash "$dir/../common/check.sh" "$1" http "$4" "$5" || rc=$?
[[ $rc == 1 ]] || exit "$rc"
tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT
"$2" "$3" "$4/http.json" "$5/http.json" "$tmp/http.json" || exit 2
cp "$5/rows.json" "$tmp/rows.json"
bash "$dir/../common/check.sh" "$1" http "$4" "$tmp"
