"""Exercise the compiled application against a new, isolated SQL + Redis pair."""
from contextlib import contextmanager
import http.client
import json
import os
import select
import subprocess
import sys
import time

app = sys.argv[1]
first, second = "9007199254741301", "9007199254741302"
env = dict(os.environ, HF_AUDIT_JOBS="1", M3_INJECT="1", HF_JOB_RULE="* * * * * *")

def check(actual, expected):
    if actual != expected:
        raise AssertionError((actual, expected))

def cli(*args):
    return json.loads(subprocess.check_output([app, *args], env=env, timeout=12))

@contextmanager
def running(*args, **changes):
    proc = subprocess.Popen([app, *args], env={**env, **changes}, text=True, stdout=subprocess.PIPE)
    try:
        yield proc
    finally:
        stopped = proc.poll() is not None
        if not stopped:
            proc.terminate()
        try:
            out, _ = proc.communicate(timeout=12)
        except subprocess.TimeoutExpired:
            proc.kill()
            proc.wait()
            raise
        if stopped or proc.returncode:
            raise RuntimeError((args, proc.returncode, out))
        if args[0] == "supervise":
            report = json.loads(out)
            check(report["Forced"], False)
            check(report["Starts"], 1)
        if args[0] == "schedule":
            check(json.loads(out)["published"], 2)

def post(host, key, expected, fault=""):
    order = dict(id=key, tenant="demo", note="audit", amount="12.3400",
                 placed_at="2024-02-29 23:59:59.123456", payload={"source": "ci"}, version=1)
    conn = http.client.HTTPConnection(host, timeout=8)
    try:
        conn.request("POST", "/orders", json.dumps(order).encode(),
                     {"Content-Type":"application/json", "X-M3-Fault":fault})
        response = conn.getresponse()
        body = response.read()
        check(response.status, expected)
        check(json.loads(body)["id"], key)
    finally:
        conn.close()

def wait(key, state, writes, sends, failed=0, generation=0):
    end = time.monotonic() + 15
    while True:
        actual = cli("job-status", "audit:"+key)
        if actual["state"] == state or time.monotonic() >= end:
            check(actual, dict(state=state, writes=writes, sends=sends,
                               failed=failed, generation=generation))
            return
        time.sleep(0.1)

with running("serve", "127.0.0.1:0") as server:
    if not select.select([server.stdout], [], [], 12)[0]:
        raise TimeoutError("HTTP listener")
    host = server.stdout.readline().strip().split()[-1]
    if not host.startswith("127.0.0.1:"):
        raise RuntimeError(host)
    post(host, first, 409, "before")
    check(cli("job-status", "audit:"+first), {"state":"absent"})
    post(host, first, 201)
    post(host, first, 200)
    wait(first, "pending", 0, 0)
    check(cli("reconcile"), {"published":1})
    check(cli("reconcile"), {"published":0})
    with running("supervise", HF_AUDIT_FAIL=first):
        wait(first, "dead", 0, 1, failed=3)
    check(cli("replay", "audit:"+first), {"state":"pending"})
    with running("supervise"), running("schedule"):
        wait(first, "done", 1, 1, generation=1)
        post(host, second, 201)
        wait(second, "done", 1, 1)
    if subprocess.run([app, "replay", "audit:"+first], env=env, timeout=10, capture_output=True).returncode == 0:
        raise AssertionError("completed job replayed")
    wait(first, "done", 1, 1, generation=1)
print("shop M4-B: rollback absent, HTTP 201/200, reconcile 1/0, 3 failed attempts -> dead (0 writes), replay -> done (1 write), scheduled new job -> done (1 write), replay done rejected, SIGTERM clean")
