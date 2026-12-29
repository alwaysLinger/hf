#!/usr/bin/env bash
# Only on disposable loopback MySQL (13306) and Redis (16379).
set -euo pipefail
cd "$(dirname "$0")/../../.."
export GOWORK=off GOTOOLCHAIN=local GORACE=atexit_sleep_ms=0 M3_DB_PORT=13306
unset HF_HTTP_ADDR HF_HTTP_MAX_JSON_BYTES HF_SHUTDOWN_GRACE HF_ORDER_DIR HF_MYSQL_DSN
unset HF_RPC_NODES HF_RPC_ETCD HF_RPC_NACOS HF_RPC_CONSUL HF_RPC_DEBUG HF_PORTAL_TENANT
unset HF_AUDIT_JOBS HF_AUDIT_FAIL HF_JOB_DRIVER HF_JOB_RULE HF_JOB_ENDPOINT M3_INJECT
unset HF_POLICY_KIND HF_POLICY_SOURCE HF_POLICY_TOKEN OTEL_EXPORTER_OTLP_TRACES_ENDPOINT
go version
work=$(mktemp -d)
trap 'rm -rf -- "$work"' EXIT
go build -mod=readonly -o "$work/bridge" ./cmd/bridge
"$work/bridge" init
go build -mod=readonly -race -o "$work/shop" ./cmd/shop

python3 - "$work" <<'PY'
import concurrent.futures
import http.client
import json
from pathlib import Path
import secrets
import select
import subprocess
import sys
import threading

work = Path(sys.argv[1])
count = 12
start = 10**16 + secrets.randbelow(10**16)
orders = [
    dict(id=str(start + i), tenant=f"m15_{i}", note=f"scope-{i}",
         amount=f"1234567890123456.{i:04d}", placed_at="2024-02-29 23:59:59.123456",
         payload={"slot": i}, version=1)
    for i in range(count)
]
invalid = dict(orders[0], id=str(start + count), amount="1.2")


def expect(actual, expected):
    if actual != expected:
        raise AssertionError((actual, expected))


def bridge(command, **params):
    raw = subprocess.check_output([work / "bridge", command], input=json.dumps(params),
                                  text=True, timeout=10)
    return json.loads(raw)


def cached(row, op="get"):
    key = f"m3:order:{row['tenant']}:{row['id']}"
    return bridge("cache", op=op, key=key, value=row["id"], ttl=120)["value"]


def post(row, status, state, steps):
    conn = http.client.HTTPConnection(host, timeout=15)
    try:
        conn.request("POST", "/orders", json.dumps(row), {"Content-Type": "application/json"})
        response = conn.getresponse()
        expect(response.status, status)
        expect(json.loads(response.read()), dict(id=row["id"], state=state, steps=steps.split()))
    finally:
        conn.close()


def batch(status, state, steps):
    barrier = threading.Barrier(count, timeout=10)

    def send(row):
        barrier.wait()
        post(row, status, state, steps)

    with concurrent.futures.ThreadPoolExecutor(max_workers=count) as pool:
        list(pool.map(send, orders))


empty = dict(row=None, outbox=0, sent=0)
for row in [*orders, invalid]:
    expect(bridge("status", id=row["id"]), empty)
    expect(cached(row), None)
    expect(cached(row, "set"), row["id"])

with subprocess.Popen([work / "shop", "serve", "127.0.0.1:0"],
                      stdout=subprocess.PIPE, text=True) as server:
    try:
        if not select.select([server.stdout], [], [], 15)[0]:
            raise TimeoutError("shop startup")
        line = server.stdout.readline().strip()
        if not line.startswith("LISTEN 127.0.0.1:"):
            raise RuntimeError("shop startup failed")
        host = line.split()[-1]
        batch(201, "committed", "guard audit.in begin insert outbox commit event cache.del audit.out")
        for row in orders:
            expect(cached(row), None)
        print("shop: 12 concurrent POST /orders, isolated IDs and exact step sequences")

        post(invalid, 422, "invalid", "guard")
        expect(bridge("status", id=invalid["id"]), empty)
        expect(cached(invalid), invalid["id"])
        expect(cached(invalid, "delete"), None)
        print("guard: HTTP 422 skipped audit, SQL and cache deletion")

        batch(200, "replayed", "guard audit.in begin replay already_sent audit.out")
        post(dict(orders[0], amount="1.0000"), 409, "conflict", "guard audit.in begin audit.out")
        for row in orders:
            expect(bridge("status", id=row["id"]), dict(row=row, outbox=1, sent=1))
        print("replay: 12 HTTP 200, one HTTP 409, one sent outbox row per order")
        if server.poll() is not None:
            raise RuntimeError("shop exited before SIGTERM")
    finally:
        if server.poll() is None:
            server.terminate()
        try:
            server.wait(timeout=10)
        except subprocess.TimeoutExpired:
            server.kill()
            raise
    expect(server.returncode, 0)
print("shop: SIGTERM exit 0")
PY
