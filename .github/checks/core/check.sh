#!/usr/bin/env bash
# Daily checks use local fixtures. Historical replay and live services are explicit.
set -euo pipefail
unset M49_EXTERNAL M41_XACK M38_REGISTRY M38_RABBIT M38_RABBIT_PASSWORD M38_KAFKA M38_NATS
unset M37_LIVE M37_SENTINEL M36_UPLOAD_TMPFS M33_LIVE M32_RELAY M31_LIVE M30_LIVE M30_NSQD M29_LIVE M28_LIVE M27_LIVE M27_CHILD_TABLE M23_SWITCH M23_LIVE M23_PASSWORD M22_PHP M22_LIVE M22_SWITCH M21_PHP M20_PHP M20_FAIL M20_GATE M19_LIVE M19_PHP HF_SECRETS_DIR M18_SOAK M18_IMAGE M16_TASKS_LIVE M16_CATALOG_LIVE HF_ENV HF_CONFIG_DIR
for name in ${!HF_CFG__@};do unset "$name";done
unset M14_COLLECTOR_URL OTEL_EXPORTER_OTLP_TRACES_ENDPOINT HF_POLICY_KIND HF_POLICY_SOURCE HF_POLICY_TOKEN
unset M13_PHP M13_GRPC_SHOP M13_CHECKOUT_PHP M5_PROTOBUF_ROOT
unset M12_DRIVER M12_REDIS M12_PHP HF_M12_CRASH_CHILD M12_SLOT_CHILD HF_JOB_DIR
unset M11_PHP HF_API_READER HF_API_WRITER
unset M10_LIVE M10_PHP M10_REPLICA M10_REPLICA_PASSWORD M10_EXIT_FIXTURE HF_MYSQL_DSN HF_M9_SOURCE
unset M9_LIVE M9_PHP M9_PG M9_MSSQL M8_PHP M8_LIVE HF_UPGRADE_SOURCE HF_UPGRADE_FROM HF_M6_SOURCE
unset HF_HTTP_ADDR HF_HTTP_MAX_JSON_BYTES HF_SHUTDOWN_GRACE HF_ORDER_DIR
cd "$(dirname "$0")/../../.."
export GOWORK=off GOTOOLCHAIN=local GORACE=atexit_sleep_ms=0 PYTHONDONTWRITEBYTECODE=1
unset HF_PORTAL_TENANT M6_SHOP M6_ES_URL M6_OBJECT_URLS M6_CONNECTION_REDIS M6_CONNECTION_NODE M6_CONNECTION_PHP HYPERF_PHP_HOME
unset HF_RPC_NODES HF_RPC_ETCD HF_RPC_NACOS HF_RPC_CONSUL HF_RPC_DEBUG M5_MULTIPLEX_ADDR M5_MULTIPLEX_SOCKET_SRC M5_GRPC_PHP
unset HF_CONSUL_INTEROP HF_NACOS_INTEROP HF_RPC_VENDOR
unset M5_DISCOVERY_CONSUL M5_DISCOVERY_NACOS M5_DISCOVERY_PHP M5_CONFIG_ETCD M5_CONFIG_ZK M5_CONFIG_NACOS M5_CONFIG_APOLLO
unset M4B_TEST_NATS M4B_TEST_NSQ M4B_TEST_NSQ_HTTP M4B_BROKER M4B_LIVE HF_AUDIT_JOBS HF_AUDIT_FAIL HF_JOB_DRIVER HF_JOB_RULE HF_JOB_ENDPOINT M4_LIVE M3_LIVE M3_DSN M3_POOL_TEST_DSN M3_REDIS_POOL_TEST M3_INJECT
case "${1:-all}" in
  all|workspace|core|adapters|static|docs|release) suite=${1:-all} ;;
  *) echo "usage: bash .github/checks/core/check.sh [all|workspace|core|adapters|static|docs|release]" >&2; exit 2;;
esac
if [[ $suite == all || $suite == static || $suite == docs ]]; then
  python3 .github/checks/core/check-layout.py
  python3 .github/checks/release/beta.py check
fi
if [[ $suite == all || $suite == static ]]; then
  (
    python3 .github/checks/core/docs-only-test.py
    python3 .github/checks/core/check-tests.py
    python3 .github/checks/core/race_test.py
    python3 .github/checks/application/bench-aop-test.py
    python3 .github/checks/skills/check-components.py
    python3 .github/checks/application/check-annotations.py --current
    python3 .github/checks/application/check-annotations-test.py
    python3 .github/checks/cli/check-candidate.py check
    python3 .github/checks/core/support.py
    python3 .github/checks/skills/skills-catalog.py
    python3 .github/checks/skills/coverage_test.py
    python3 .github/checks/release/original.py
    python3 .github/checks/release/test_original.py
    python3 .github/checks/history/replay-history-test.py
    python3 .github/checks/history/prepare-calibration-test.py
    python3 .github/checks/cli/cli6-test.py
    python3 .github/checks/cli/app-compat-paths-test.py
    for script in .github/checks/*/*.sh labs/run.sh labs/*/*.sh; do bash -n "$script"; done
    python3 - <<'PYTHON'
from pathlib import Path
for script in Path(".github/checks").glob("*/*.py"):
    compile(script.read_bytes(), str(script), "exec")
PYTHON
  )
fi
if [[ $suite == all || $suite == workspace ]];then
  (
    unset GOWORK
    python3 - <<'PYTHON'
import json, pathlib, subprocess
go = json.loads(subprocess.check_output(["go","work","edit","-json"]))
members = {pathlib.Path(m["DiskPath"]) for m in go["Use"]}
expected = {pathlib.Path(".")} | {p.parent for p in pathlib.Path(".").rglob("go.mod") if not {".git", "vendor"}.intersection(p.parts)}
if expected != members:
    raise SystemExit(f"go.work membership drift: {members ^ expected}")
framework = "github.com/hyperf/hf"
modules = {d/"go.mod": "/".join((framework, *d.parts)) for d in members}
modules[pathlib.Path("runtime.mod")] = framework
for path, expected_path in sorted(modules.items()):
    spec = json.loads(subprocess.check_output(["go", "mod", "edit", "-json", path]))
    actual = spec["Module"]["Path"]
    if actual != expected_path:
        raise SystemExit(f"{path}: expected {expected_path}, found {actual}")
packages = ["./..." if d == pathlib.Path(".") else "./"+str(d)+"/..." for d in sorted(members)]
print(f"Checking {len(members)} workspace modules", flush=True)
subprocess.run(["python3", ".github/checks/core/race.py", "workspace", *packages], check=True)
PYTHON
    go run ./cmd/hf check .
  )
fi
if [[ $suite == all || $suite == core ]];then
  go version
  bash .github/checks/core/http-boundaries.sh
  bash .github/checks/core/http-recovery.sh core
  bash .github/checks/data/database-recovery.sh core
  bash .github/checks/messaging/failover-registry.sh core
  bash .github/checks/data/data-boundaries.sh core
  bash .github/checks/messaging/redis-boundaries.sh core
  go vet ./...
  python3 .github/checks/core/race.py core ./...
  bash .github/checks/core/dependencies.sh mutations
  go run ./cmd/hf check .
  tmp=$(mktemp -d)
  trap 'rm -rf -- "$tmp"' EXIT
  go build -o "$tmp/hf" ./cmd/hf
  "$tmp/hf" new "$tmp/demo" example.org/demo
  (cd "$tmp/demo" && go test -race -count=1 ./... && cd framework && go test -count=1 ./...)
  # Exercise the generated handlers in a single, already verified offline app.
  cp -R .github/checks/application/testdata/callscopes/. "$tmp/demo/"
  (
    cd "$tmp/demo"
    ../hf generate .
    ../hf check .
    go test -mod=readonly -race -count=1 -v -run '^TestCallScopes$' . | tee "$tmp/scopes.log"
    grep -q '^--- PASS: TestCallScopes (' "$tmp/scopes.log"
  )
  bash .github/checks/cli/check-consumer.sh
  bash .github/checks/application/shop.sh
  (
   go run ./internal/apicheck -check internal/apicheck/testdata/api.txt
   python3 .github/checks/cli/check-licenses.py --check --hf "$tmp/hf"
  )
fi
if [[ $suite == all || $suite == adapters ]];then
  for mod in labs/*/go.mod;do
    (cd "$(dirname "$mod")"
     echo "Checking $PWD"
     go vet -mod=readonly ./...
     go test -mod=readonly -race -count=1 ./...
     go mod verify)
  done
fi
if [[ $suite == all || $suite == release ]];then
  (
   go mod tidy -diff
   bash .github/checks/cli/cli-demo.sh
   bash .github/checks/application/web-check.sh demo
   bash .github/checks/messaging/jobs-demo.sh
   bash .github/checks/services/services-demo.sh
   bash .github/checks/services/observe-demo.sh
   bash .github/checks/application/extensions-demo.sh
   bash .github/checks/application/starter-demo.sh
   bash .github/checks/application/contracts-demo.sh
   bash .github/checks/application/parity-demo.sh
   bash .github/checks/application/kernel-demo.sh
   bash .github/checks/core/check-guide.sh
   bash .github/checks/cli/check-install.sh)
fi
