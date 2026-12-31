#!/usr/bin/env bash
# Use a new, empty CI MySQL database and a disposable standalone Redis.
# All user code and generated files stay in a fresh application.
set -euo pipefail
cd -P "$(dirname "$0")/../../.."
root=$PWD
work=$(mktemp -d)
trap 'rm -rf -- "$work"' EXIT
export GOWORK=off GOTOOLCHAIN=local GOFLAGS= GORACE=atexit_sleep_ms=0
for var in ${!HF_@}; do unset "$var"; done
go version
go build -mod=readonly -o "$work/hf" ./cmd/hf
export GOPROXY=off GONOPROXY=none GOVCS='*:off'
cd "$work"
./hf new --preset minimal --with cache,schedule,queue,database,rpc demo example.org/demo
cd demo
cp -R "$root/.github/checks/application/testdata/explicit/." .
cp "$root/internal/acceptance/testdata/guide/outbox.go" modules/app/
../hf generate .
../hf check .
../hf aop check --strict --json > "$work/bindings"
python3 -B - "$work/bindings" <<'PY'
import json, sys
report = json.load(open(sys.argv[1]))
hooks = [(h["target"], h["advice"], h["source"], h["required"]) for h in report["compile"]]
if not report["ok"] or not report["compile_checked"] or hooks != [("Title", "remember", "annotation", True)]:
    raise SystemExit(f"unexpected binding: {report}")
PY
# A skipped or unwoven test cannot stand in for the cached behavior.
if go test -mod=readonly -count=1 ./modules/cacheonly > "$work/plain" 2>&1 ||
   ! grep -Fq 'required weaving was not applied' "$work/plain"; then
    cat "$work/plain" >&2
    exit 1
fi

export HF_EXAMPLES_REDIS=1 HF_EXAMPLES_MYSQL=1
../hf go test -mod=readonly -race -count=1 -timeout=120s -v ./... | tee "$work/results"
python3 -B - "$work/results" <<'PY'
from collections import Counter
from pathlib import Path
import re, sys
text = Path(sys.argv[1]).read_text()
expected = ["TestApp", "TestPreviewContract", "TestDispatch", "TestRefundReceipt",
            "TestRouteAndRPC", "TestBreakerAndCancellation", "TestTicksStop", "TestTicksRedis"]
expected.extend(f"TestCachedTitle/{mode}/{case}" for mode in ("explicit", "woven")
                for case in ("empty", "error", "canceled", "tenant", "invalidate", "concurrent"))
seen = Counter(re.findall(r"^\s*--- PASS: (\S+)", text, re.M))
if "--- SKIP:" in text or any(seen[name] != 1 for name in expected):
    raise SystemExit(f"expected one run of each component example and no skips, got {seen}")
print(f"Component examples: {len(expected)} cases passed")
PY
