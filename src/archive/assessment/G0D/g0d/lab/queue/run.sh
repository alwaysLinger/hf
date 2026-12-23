#!/usr/bin/env bash
set -euo pipefail
here="$(cd "$(dirname "$0")" && pwd)"
export G0C_ROOT="$(cd "${G0C_ROOT:-$here/../../../g0c}" && pwd)"
cd "$here"
(cd "$G0C_ROOT" && sha256sum -c --quiet "$here/source.sha256")
export GOWORK=off GOTOOLCHAIN=local
bash "$G0C_ROOT/lab/mysql/mysql.sh" run bash -euc '
 source "$G0C_ROOT/lab/fixture.env"
 python3 -B experiment.py
'
python3 -B project.py
