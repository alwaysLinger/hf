"""Exercise the generated executable over CLI, HTTP and a real SIGTERM."""
import concurrent.futures
import http.client
import json
import os
import pathlib
import selectors
import signal
import socket
import subprocess
import sys
import time

work = pathlib.Path(sys.argv[1])
exe = work / "demo/dist/app"
expected = {
    "config": {"label": ["first", "second"], "steps": ["a", "b"], "nested": {"x": 1, "y": 2}},
    "di": [True] * 4,
    "children": ["acme:one", "acme:two"],
    "parent": "acme",
}


def require(ok, detail):
    if not ok:
        raise RuntimeError(str(detail))


def verify(raw):
    # Distinguish JSON booleans from numbers, and ignore only object key order.
    require(json.dumps(json.loads(raw), sort_keys=True) == json.dumps(expected, sort_keys=True), raw)


verify((work / "go.json").read_text())
if os.environ.get("M20_PHP") == "1":
    verify((work / "php.json").read_text())
    print("M20 PHP parity: merged config, 4 DI identities, 2 children and parent matched")

args = [exe, "serve", "127.0.0.1:0"]
for stage, message in [("config", "config provider failed"), ("start", "orders start failed")]:
    run = subprocess.run(args, env=dict(os.environ, M20_FAIL=stage),
                         capture_output=True, text=True, timeout=10)
    log = run.stdout + run.stderr
    require(run.returncode != 0 and "LISTEN" not in log and message in log and
            "fixture-password" not in log, "unexpected startup result for " + stage)
print("M20 generated app: config and start failures exited before LISTEN")


def request(hold=False):
    client = http.client.HTTPConnection(host, port, timeout=20)
    try:
        client.request("GET", "/orders?hold" if hold else "/orders")
        resp = client.getresponse()
        raw = resp.read()
        require(resp.status == 200, (resp.status, raw))
        verify(raw)
    finally:
        client.close()


def wait_for(fn, detail):
    deadline = time.monotonic() + 6
    while not fn():
        require(time.monotonic() < deadline and app.poll() is None, detail)
        time.sleep(0.01)


def closed():
    try:
        with socket.create_connection((host, port), timeout=1):
            return False
    except ConnectionRefusedError:
        return True
    except (ConnectionResetError, ConnectionAbortedError):
        # The SYN can cross listener shutdown. A reset is not proof of
        # closure. Retry until a new connection is actually refused.
        return False


app = subprocess.Popen(args, env=dict(os.environ, M20_GATE=str(work), HF_SHUTDOWN_GRACE="10s"),
                       stdout=subprocess.PIPE, text=True)
try:
    with selectors.DefaultSelector() as sel:
        sel.register(app.stdout, selectors.EVENT_READ)
        require(sel.select(10), "missing LISTEN")
    line = app.stdout.readline().strip()
    require(line.startswith("LISTEN 127.0.0.1:"), line)
    host, port = line.split()[1].split(":")
    port = int(port)
    with concurrent.futures.ThreadPoolExecutor(8) as pool:
        list(pool.map(request, [False] * 16))
        held = pool.submit(request, True)
        try:
            wait_for((work / "entered").exists, "request never entered")
            app.send_signal(signal.SIGTERM)
            wait_for(closed, "listener still accepting connections")
            require(not (work / "counts").exists() and not held.done(), "premature cleanup")
        finally:
            (work / "release").touch()
        held.result(timeout=12)
    require(app.wait(timeout=12) == 0, "exit after SIGTERM")
    counts = (work / "counts").read_text()
    require(counts == "1 1 1 51 51 68", counts)
    print("M20 generated app: 17 HTTP 200, SIGTERM drained, 51 sessions closed, 68 advice calls, 1 stop and release")
finally:
    if app.poll() is None:
        app.kill()
    app.wait()
