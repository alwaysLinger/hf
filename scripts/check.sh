#!/usr/bin/env bash
# Continuous checks use local tests and recorded observations. Live runs are separate.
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
cd "$(dirname "$0")/../src"
export GOWORK=off GOTOOLCHAIN=local GORACE=atexit_sleep_ms=0 PYTHONDONTWRITEBYTECODE=1
unset HF_PORTAL_TENANT M6_SHOP M6_ES_URL M6_OBJECT_URLS M6_CONNECTION_REDIS M6_CONNECTION_NODE M6_CONNECTION_PHP HYPERF_PHP_HOME
unset HF_RPC_NODES HF_RPC_ETCD HF_RPC_NACOS HF_RPC_CONSUL HF_RPC_DEBUG M5_MULTIPLEX_ADDR M5_GRPC_PHP
unset M5_DISCOVERY_CONSUL M5_DISCOVERY_NACOS M5_DISCOVERY_PHP M5_CONFIG_ETCD M5_CONFIG_ZK M5_CONFIG_NACOS M5_CONFIG_APOLLO
unset M4B_TEST_NATS M4B_TEST_NSQ M4B_TEST_NSQ_HTTP M4B_BROKER M4B_LIVE HF_AUDIT_JOBS HF_AUDIT_FAIL HF_JOB_DRIVER HF_JOB_RULE HF_JOB_ENDPOINT M4_LIVE M3_LIVE M3_DSN M3_POOL_TEST_DSN M3_REDIS_POOL_TEST M3_INJECT
case "${1:-all}" in
  all|workspace|core|adapters|records|release) suite=${1:-all} ;;
  *) echo "usage: bash scripts/check.sh [all|workspace|core|adapters|records|release]" >&2; exit 2;;
esac
if [[ $suite == all || $suite == workspace ]];then
  (
    cd ..
    unset GOWORK
    python3 - <<'PYTHON'
import json, pathlib, subprocess
go = json.loads(subprocess.check_output(["go","work","edit","-json"]))
members = {pathlib.Path(m["DiskPath"]) for m in go["Use"]}
expected = {pathlib.Path(".")} | {p.parent for p in pathlib.Path("src").rglob("go.mod") if "archive" not in p.parts and "vendor" not in p.parts}
if expected != members:
    raise SystemExit(f"go.work membership drift: {members ^ expected}")
framework = "github.com/hyperf/hf"
modules = {d/"go.mod": "/".join((framework, *d.parts)) for d in members}
modules[pathlib.Path("src/runtime.mod")] = framework
for path, expected_path in sorted(modules.items()):
    spec = json.loads(subprocess.check_output(["go", "mod", "edit", "-json", path]))
    actual = spec["Module"]["Path"]
    if actual != expected_path:
        raise SystemExit(f"{path}: expected {expected_path}, found {actual}")
packages = ["./..." if d == pathlib.Path(".") else "./"+str(d)+"/..." for d in sorted(members)]
print(f"Checking {len(members)} workspace modules", flush=True)
subprocess.run(["go","test","-race","-count=1",*packages],check=True)
PYTHON
    go run ./src/cmd/hf check .
  )
fi
if [[ $suite == all || $suite == core ]];then
  go version
  bash ../scripts/m21-http.sh
  bash ../scripts/m36-http.sh core
  bash ../scripts/m37-recovery.sh core
  bash ../scripts/m38-registry.sh core
  bash ../scripts/m22-data.sh core
  bash ../scripts/m23-redis.sh core
  go vet ./...
  go test -race -count=1 ./...
  go run ./cmd/hf check .
  tmp=$(mktemp -d)
  trap 'rm -rf -- "$tmp"' EXIT
  go build -o "$tmp/hf" ./cmd/hf
  "$tmp/hf" new "$tmp/demo" example.org/demo
  (cd "$tmp/demo" && go test -race ./... && cd framework && go test ./...)
  bash ../scripts/check-consumer.sh
  (
   cd ..
   go run ./src/internal/apicheck -check plans/api.txt
   python3 scripts/m7-licenses.py --check --hf "$tmp/hf"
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
if [[ $suite == all || $suite == records ]];then
  python3 ../scripts/stage.py verify
  python3 ../scripts/check-layout.py
  python3 ../scripts/m4b-records.py --check
  python3 ../scripts/m5-records.py --check
  python3 ../scripts/m6-records.py --check
  python3 ../scripts/m7-records.py --check
  python3 ../scripts/m8-records.py --check
  python3 ../scripts/m9-records.py --check
  python3 ../scripts/m10-records.py --check
  python3 ../scripts/m11-records.py --check
  python3 ../scripts/m12-records.py --check
  python3 ../scripts/m13-records.py --check
  python3 ../scripts/m14-records.py --check
  python3 ../scripts/m15-records.py --check
  python3 ../scripts/m16-records.py --check
  python3 ../scripts/m17-records.py --check
  python3 ../scripts/m18-records.py --check
  python3 ../scripts/m19-records.py --check
  python3 ../scripts/m20-records.py --check
  python3 ../scripts/m24-candidate.py check
  python3 ../scripts/m25-release.py check
  python3 ../scripts/m26-evidence.py
  python3 ../scripts/m27-records.py
  python3 ../scripts/m28-records.py
  python3 ../scripts/m29-records.py
  python3 ../scripts/m30-records.py
  python3 ../scripts/m31-records.py
  python3 ../scripts/m32-records.py
  python3 ../scripts/m33-records.py
  python3 ../scripts/m34-records.py
  python3 ../scripts/m35-audit.py
  python3 ../scripts/m36-records.py
  python3 ../scripts/m37-records.py
  python3 ../scripts/m38-records.py
  python3 ../scripts/m39-records.py
  python3 ../scripts/m40-records.py
  python3 ../scripts/m41-records.py
  for version in go1.26.12 go1.27.0; do
    python3 ../scripts/m41-report.py "../plans/m41/evidence/$version"
  done
  python3 ../scripts/m42-history.py
  python3 ../scripts/m42-package.py check
  python3 ../scripts/m42-records.py
  for version in go1.26.12 go1.27.0; do
    python3 ../scripts/m42-report.py "../plans/m42/baseline/$version" --baseline
    python3 ../scripts/m42-report.py "../plans/m42/evidence/$version"
  done
  python3 ../scripts/m42-compare.py
  python3 ../scripts/m43-history.py
  python3 ../scripts/m43-package.py check
  python3 ../scripts/m43-records.py
  for version in go1.26.12 go1.27.0; do
    python3 ../scripts/m43-report.py "../plans/m43/evidence/$version"
    python3 ../scripts/m43-report.py "../plans/m43/transport/$version" --transport
  done
  python3 ../scripts/m43-tables.py
  python3 ../scripts/m44-history.py
  python3 ../scripts/m44-records.py
  python3 ../scripts/m44-schedule-test.py
  python3 ../scripts/m44-report-test.py
  for version in go1.26.12 go1.27.0; do
    python3 ../scripts/m44-report.py "../plans/m44/evidence/$version"
  done
  python3 ../scripts/m44-tables.py
  python3 ../scripts/m45-history.py
  python3 ../scripts/m45-records.py
  python3 ../scripts/m45-redis-test.py
  for version in go1.26.12 go1.27.0; do
    python3 ../scripts/m45-report.py "../plans/m45/evidence/$version"
  done
  python3 ../scripts/m45-tables.py
  python3 ../scripts/m46-history.py
  python3 ../scripts/m46-records.py
  python3 ../scripts/m46-queues-test.py
  for version in go1.26.12 go1.27.0; do
    python3 ../scripts/m46-report.py "../plans/m46/evidence/$version"
  done
  python3 ../scripts/m46-tables.py
  python3 ../scripts/m47-records.py
  python3 ../scripts/m47-archive-test.py
  for version in go1.26.12 go1.27.0; do
    python3 ../scripts/m47-report.py "../plans/m47/evidence/$version"
  done
  python3 ../scripts/m47-tables.py
  python3 ../scripts/m48-records.py
  python3 ../scripts/m48-watch-test.py
  python3 ../scripts/m48-negative.py
  for version in go1.26.12 go1.27.0; do
    python3 ../scripts/m48-report.py "../plans/m48/evidence/$version"
  done
  python3 ../scripts/m48-tables.py
  python3 ../scripts/m52-catalog.py
  python3 ../scripts/m52-check.py
  python3 ../scripts/m49-scope.py
  python3 ../scripts/m49-archive-test.py
  python3 ../scripts/m49-watch-test.py
  python3 ../scripts/m49-negative.py
  for version in go1.26.12 go1.27.0; do
    python3 ../scripts/m49-report.py "../plans/m49/evidence/$version/initial" --initial
    python3 ../scripts/m49-report.py "../plans/m49/evidence/$version" --stopped
  done
  python3 ../scripts/m49-tables.py
  python3 ../scripts/m50-test.py
  python3 ../scripts/m50-load-test.py
  python3 ../scripts/m50-probe-test.py
  python3 ../scripts/m50-check.py
  python3 ../scripts/m51-observer-test.py
  python3 ../scripts/m51-archive-test.py
  python3 ../scripts/m51-test.py
  python3 ../scripts/m51-check.py
  python3 labs/verify/recorded.py
  for script in ../scripts/*.sh labs/run.sh labs/*/*.sh;do bash -n "$script";done
fi
if [[ $suite == all || $suite == release ]];then
  (cd ..
   go mod tidy -diff
   bash scripts/m7-demo.sh
   bash scripts/m11-check.sh demo
   bash scripts/m12-demo.sh
   bash scripts/m13-demo.sh
   bash scripts/m14-demo.sh
   bash scripts/m15-demo.sh
   bash scripts/m16-demo.sh
   bash scripts/m17-demo.sh
   bash scripts/m19-demo.sh
   bash scripts/m20-demo.sh
   bash scripts/check-guide.sh
   bash scripts/m7-release.sh)
fi
