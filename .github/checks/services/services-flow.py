"""Two real shop providers and one gateway using a disposable registry and MySQL."""
from contextlib import contextmanager
import http.client
import json
import os
import re
import secrets
import select
import subprocess
import sys
import time
from urllib.parse import urlsplit

exe, kind = sys.argv[1:]
if kind not in ("consul", "nacos"):
    raise ValueError("expected consul or nacos")
address = os.environ["M5_DISCOVERY_" + kind.upper()]
if urlsplit(address).hostname != "127.0.0.1":
    raise ValueError("require local disposable registry")
env = dict(os.environ, **{"HF_RPC_" + kind.upper(): address})


def expect(actual, expected):
    if actual != expected:
        raise AssertionError((actual, expected))


@contextmanager
def instance(command, *args):
    child = subprocess.Popen([exe, command, "127.0.0.1:0", *args],
                             env=env, text=True, stdout=subprocess.PIPE)
    try:
        if not select.select([child.stdout], [], [], 12)[0]:
            raise TimeoutError(command)
        line = child.stdout.readline().strip()
        if not re.fullmatch(r"LISTEN 127\.0\.0\.1:[0-9]+", line):
            raise RuntimeError((command, line))
        yield line.split()[-1]
    finally:
        if child.poll() is not None:
            raise RuntimeError((command, "unexpected exit", child.returncode))
        child.terminate()
        try:
            child.communicate(timeout=12)
        except subprocess.TimeoutExpired:
            child.kill()
            child.wait()
            raise
        expect(child.returncode, 0)


def request(host, path, payload=None, headers=None):
    conn = http.client.HTTPConnection(host, timeout=6)
    try:
        if payload is not None:
            conn.request("POST", path, json.dumps(payload).encode(),
                         {"Content-Type": "application/json"})
        else:
            conn.request("GET", path, headers=headers or {})
        res = conn.getresponse()
        return res.status, res.read().decode(), res.getheader("X-Request-ID")
    finally:
        conn.close()


def ready(gateway, count):
    deadline = time.monotonic() + 18
    while True:
        status, body, _ = request(gateway, "/ready")
        if (status, body.strip()) == (200 if count else 503, str(count)):
            return
        if time.monotonic() >= deadline:
            raise TimeoutError((kind, count, status, body))
        time.sleep(.1)


def metrics(host):
    status, body, _ = request(host, "/metrics")
    expect(status, 200)
    if "hf-span-private" in body or order in body:
        raise RuntimeError("request labels leaked")
    fields = dict(line.split() for line in body.splitlines() if not line.startswith("#"))
    count = int(fields["hf_span_duration_seconds_count"])
    expect(int(fields['hf_span_duration_seconds_bucket{le="+Inf"}']), count)
    return count


order = str(9007199254742000 + secrets.randbelow(10**12))
row = dict(id=order, tenant="demo", amount="1234567890123456.1200", note=None,
           placed_at="2024-02-29 23:59:59.123456", payload={"stage": "m13"}, version=1)
path = "/orders/" + order


def fetch(host):
    status, body, rid = request(host, path, headers={"X-Request-ID": "hf-span-private"})
    expect((status, rid), (200, "hf-span-private"))
    expect(json.loads(body), {k: row[k] for k in ("id", "amount", "version")})


with instance("serve") as shop:
    expect(request(shop, "/orders", row)[0], 201)
with instance("rpc-gateway") as gateway:
    ready(gateway, 0)
    expect(request(gateway, path)[0], 503)
    with instance("rpc-serve", "orders-a") as a:
        ready(gateway, 1)
        fetch(gateway)
        expect(request(gateway, "/orders/01")[0], 400)
        expect(request(gateway, "/orders/9007199254741310")[0], 404)
        expect(request(gateway, path, headers={"Traceparent": "bad"})[0], 400)
        with instance("rpc-serve", "orders-b") as b:
            ready(gateway, 2)
            before = metrics(a), metrics(b)
            fetch(gateway)
            fetch(gateway)
            expect((metrics(a), metrics(b)), (before[0] + 1, before[1] + 1))
        ready(gateway, 1)
        fetch(gateway)
        print(kind, "shop: two live providers shared calls equally, survivor served the next request")
    ready(gateway, 0)
    expect(request(gateway, path)[0], 503)
    with instance("rpc-serve", "orders-c"):
        ready(gateway, 1)
        fetch(gateway)
    ready(gateway, 0)
    if metrics(gateway) < 10:
        raise AssertionError("missing gateway, client or attempt observations")
print(kind, "shop: membership 0/1/2/1/0/1/0; 503, 400, 404, exact ID and DECIMAL, trace and drain verified")
