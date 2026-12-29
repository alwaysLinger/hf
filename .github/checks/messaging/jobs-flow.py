"""Run multiple real instances against the same disposable MySQL and Redis."""
from concurrent.futures import ThreadPoolExecutor
from contextlib import contextmanager
import http.client
import json
import os
import secrets
import select
import subprocess
import sys
import time

exe = sys.argv[1]
env = dict(os.environ, HF_JOB_RULE="* * * * * *", HF_JOB_DRIVER="redis")
order = str(9007199254742000 + secrets.randbelow(10**12))
key = "receipt:" + order


def expect(value, expected):
    if value != expected:
        raise AssertionError((value, expected))


def cmd(*args):
    return subprocess.check_output([exe, "jobs", *args], env=env, text=True, timeout=10).strip()


@contextmanager
def running(*args):
    child = subprocess.Popen([exe, *args], env=env, stdout=subprocess.PIPE, text=True)
    try:
        yield child
    finally:
        if child.poll() is not None:
            raise RuntimeError("unexpected service exit")
        child.terminate()
        try:
            child.communicate(timeout=12)
        except subprocess.TimeoutExpired:
            child.kill()
            child.wait()
            raise
        expect(child.returncode, 0)


def wait(job, state):
    deadline = time.monotonic() + 16
    while True:
        record = json.loads(cmd("status", job))
        if record["state"] == state:
            return record
        if time.monotonic() >= deadline:
            raise TimeoutError((job, record))
        time.sleep(.06)


with running("serve", "127.0.0.1:0") as service:
    if not select.select([service.stdout], [], [], 12)[0]:
        raise TimeoutError("waiting for service")
    line = service.stdout.readline().strip()
    if not line.startswith("LISTEN 127.0.0.1:"):
        raise RuntimeError("expected local host")
    # The order does not exist yet. The same idempotency key submitted twice
    # must retain its original deadline and attempt budget.
    expect(cmd("enqueue", order, "300ms"), key)
    original = wait(key, "scheduled")
    expect(cmd("enqueue", order), key)
    expect(wait(key, "scheduled"), original)
    with running("jobs", "work"):
        failed = wait(key, "dead")
        expect(failed["attempts"], 3)
        expect(failed["reason"], "retry")
        expect(key in json.loads(cmd("dead")), True)
    print("shop: duplicate enqueue preserved delay; missing SQL row parked after 3 attempts")
    buyer = dict(id=order, tenant="demo", note="receipt", amount="12.3400",
                 placed_at="2024-02-29 23:59:59.123456", payload={"source": "ci"}, version=1)
    conn = http.client.HTTPConnection(line.split()[-1], timeout=10)
    try:
        conn.request("POST", "/orders", json.dumps(buyer).encode(), {"Content-Type": "application/json"})
        res = conn.getresponse()
        expect(res.status, 201)
        expect(json.loads(res.read())["id"], order)
    finally:
        conn.close()
    expect(cmd("replay", key), key)
    with running("jobs", "work"), running("jobs", "work"):
        success = wait(key, "done")
        expect(success["message"]["generation"], 1)
        expect(success["attempts"], 1)
        expect(success["result"], {"id": order, "amount": "12.3400"})
        expect(key in json.loads(cmd("dead")), False)
        expect(cmd("enqueue", order), key)
        expect(wait(key, "done"), success)
        bad = subprocess.run([exe, "jobs", "replay", key], env=env, timeout=10, capture_output=True)
        if bad.returncode == 0:
            raise AssertionError("replay accepted on a successful job")
        print("shop: HTTP 201, new worker pair, generation 1 completed once; replay of done rejected")
        tick = str(int(time.time()) - 1)
        scheduled = "orders:" + tick
        with ThreadPoolExecutor(max_workers=2) as pool:
            results = list(pool.map(lambda _: cmd("schedule", tick), range(2)))
        expect(results.count(scheduled), 1)
        expect(cmd("schedule", tick), "already completed")
        result = wait(scheduled, "done")
        expect(result["attempts"], 1)
        if result["result"]["count"] < 1:
            raise AssertionError("missing SQL projection")
print("shop: two schedulers published one slot, delayed peer skipped, SQL count read, SIGTERM clean")
