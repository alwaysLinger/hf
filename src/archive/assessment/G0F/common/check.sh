#!/usr/bin/env bash
# Compare the configured pair of captures. One binary, two commands.
set -eu
if [[ $# != 4 ]]; then echo 'check.sh HFDIFF {http|drain} EXPECT ACTUAL' >&2; exit 2; fi
bin=$1; mode=$2; left=$3; right=$4
a=0; b=0
case "$mode" in
  http) "$bin" http --paths "$left/http.json" "$right/http.json" || a=$? ;;
  drain) "$bin" drain --key case --paths "$left/drain.json" "$right/drain.json" || a=$? ;;
  *) exit 2 ;;
esac
"$bin" rows --key case --paths "$left/rows.json" "$right/rows.json" || b=$?
if ((a>2 || b>2)); then exit 3; fi
if ((a>b)); then exit "$a"; fi
exit "$b"
