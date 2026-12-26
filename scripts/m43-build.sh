#!/usr/bin/env bash
# Build two disposable consumers through the same offline module installation path.
set -euo pipefail
cd -P "$(dirname "$0")/.."
if [[ $# -lt 1 || $# -gt 2 || ( $# == 2 && $2 != --transport ) || $1 != /* || -e $1 || -L $1 ]]; then
  echo "usage: bash scripts/m43-build.sh NEW_ABSOLUTE_DIRECTORY [--transport]" >&2
  exit 2
fi
out=$(realpath -m -- "$1")
[[ $out != "$PWD" && $out != "$PWD/"* ]]
if [[ ${2:-} == --transport ]]; then
  bash scripts/m42-build.sh "$out/tcp" --m43-local
  cp -R "$out/tcp" "$out/unix"
  exit 0
fi
for arm in old new; do
  bash scripts/m42-build.sh "$out/$arm" "--m43-$arm"
done
python3 - "$out" <<'PY'
from pathlib import Path
import json, sys
a, b = (json.loads((Path(sys.argv[1])/arm/"build.json").read_bytes()) for arm in ("old", "new"))
if (any(a[k] != b[k] for k in ("go", "sources", "config_sha256")) or
        a["app_sha256"] == b["app_sha256"] or (a["redis"], b["redis"]) != ("v9.17.2", "v9.17.3")):
    raise ValueError("unmatched crossover deployments")
print("M43:", a["go"], "paired builds with matching probes and configuration")
PY
