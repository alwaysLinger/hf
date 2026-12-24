"""Exercise the generated service's real HTTP, process and CLI boundaries."""
import contextlib
import http.client
import json
import os
from pathlib import Path
import select
import signal
import socket
import subprocess
import time


DATA = Path("data").resolve()
ENV = dict(os.environ, HF_HTTP_ADDR="127.0.0.1:0", HF_ORDER_DIR=str(DATA),
           HF_HTTP_MAX_JSON_BYTES="512", HF_SHUTDOWN_GRACE="5s")
ORDER = {"id": "9007199254740993", "amount": "1234567890123456.78"}
EXPECTED = {**ORDER, "label": "order-cn-" + ORDER["id"]}
PATH = "/orders/" + ORDER["id"] + "/receipt"


def expect(actual, wanted):
    if actual != wanted:
        raise AssertionError(f"got {actual!r}, expected {wanted!r}")


def cli(*args):
    return subprocess.check_output(["./storefront", *args], text=True,
                                   timeout=10, env=ENV).strip()


@contextlib.contextmanager
def serve():
    proc = subprocess.Popen(["./storefront", "serve"], env=ENV,
                            stdout=subprocess.PIPE, text=True)
    try:
        if not select.select([proc.stdout], [], [], 10)[0]:
            raise TimeoutError("missing LISTEN")
        line = proc.stdout.readline().strip()
        if not line.startswith("LISTEN 127.0.0.1:"):
            raise RuntimeError(line)
        yield proc, line.split()[-1]
    finally:
        if proc.poll() is None:
            proc.terminate()
        try:
            expect(proc.wait(timeout=10), 0)
        except subprocess.TimeoutExpired:
            proc.kill()
            proc.wait()
            raise
        finally:
            proc.stdout.close()


def request(host, method, path, status, body=None, media="application/json"):
    client = http.client.HTTPConnection(host, timeout=6)
    try:
        client.request(method, path, json.dumps(body) if body is not None else None,
                       {"Content-Type": media})
        res = client.getresponse()
        data = res.read()
        expect(res.status, status)
        if res.status == 201:
            expect(res.getheader("Location"), PATH)
        if res.getheader("Content-Type") == "application/json":
            return json.loads(data)
        return data.decode()
    finally:
        client.close()


def drain(proc, host):
    # The server acknowledges Expect only when the admitted handler reads
    # the body. Hold it there until the listener has stopped accepting.
    address = ("127.0.0.1", int(host.split(":")[-1]))
    body = b'{"id":"42","amount":"1.00"}'
    with socket.create_connection(address, timeout=6) as conn:
        conn.sendall(("POST /orders HTTP/1.1\r\nHost: " + host +
                      "\r\nExpect: 100-continue\r\nContent-Type: application/json"
                      "\r\nContent-Length: " + str(len(body)) + "\r\n\r\n").encode())
        with conn.makefile("rb") as reader:
            expect(reader.readline(), b"HTTP/1.1 100 Continue\r\n")
            expect(reader.readline(), b"\r\n")
        proc.send_signal(signal.SIGTERM)
        deadline = time.monotonic() + 3
        while True:
            try:
                with socket.create_connection(address, timeout=1):
                    pass
            except ConnectionRefusedError:
                break
            except ConnectionResetError:
                # A probe racing listener shutdown can be reset during connect.
                # Require a subsequent refusal within the same deadline.
                pass
            if time.monotonic() >= deadline:
                raise TimeoutError("listener still accepts requests")
            time.sleep(.01)
        expect(proc.poll(), None)
        conn.sendall(body)
        with http.client.HTTPResponse(conn) as res:
            res.begin()
            expect(res.status, 201)
            expect(json.loads(res.read())["id"], "42")
    expect(proc.wait(timeout=8), 0)


def main():
    with serve() as (proc, host):
        expect(request(host, "GET", "/healthz", 200), "ok")
        request(host, "GET", PATH, 404)
        request(host, "POST", "/orders", 415, ORDER, "text/plain")
        request(host, "POST", "/orders", 413, {"id": "x" * 513})
        request(host, "POST", "/orders", 422, dict(ORDER, amount="0.00"))
        expect(request(host, "POST", "/orders", 201, ORDER), EXPECTED)
        expect(request(host, "POST", "/orders", 200, ORDER), EXPECTED)
        request(host, "POST", "/orders", 409, dict(ORDER, amount="1.00"))
        expect(request(host, "GET", PATH, 200), EXPECTED)
        expect(json.loads(cli("receipt", ORDER["id"])), EXPECTED)
        expect(json.loads(cli("order", "42"))["label"], "order-cn-42")
        expect(cli("notify", "42"), "handled notify:42")
        print("HTTP 404/415/413/422/201/200/409; CLI and HTTP agree on exact ID and amount")
        drain(proc, host)
        print("SIGTERM stopped admission; in-flight POST completed with 201; exit=0")
    with serve() as (_, host):
        expect(request(host, "GET", PATH, 200), EXPECTED)
        expect(request(host, "POST", "/orders", 200, ORDER), EXPECTED)
        expect(request(host, "GET", "/orders/42/receipt", 200)["amount"], "1.00")
    expect(sorted(p.name for p in DATA.iterdir()), ["42.json", ORDER["id"] + ".json"])
    invalid = dict(ENV, HF_ORDER_DIR=str(DATA / "42.json"))
    result = subprocess.run(["./storefront", "serve"], env=invalid,
                            timeout=10, capture_output=True, text=True)
    if result.returncode == 0 or "LISTEN" in result.stdout or "order-ledger" not in result.stderr:
        raise AssertionError("invalid data directory must stop startup")
    expect(json.loads(cli("receipt", ORDER["id"])), EXPECTED)
    print("restart restored two receipts; replay=200; invalid directory refused before LISTEN")


if __name__ == "__main__":
    main()
