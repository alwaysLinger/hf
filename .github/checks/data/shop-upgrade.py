"""Run two real shop binaries in sequence on fresh loopback MySQL and Redis."""
import hashlib
import http.client
import json
import os
from pathlib import Path
import select
import subprocess
import tempfile

ROOT = Path(__file__).resolve().parents[3]
OLD = Path(os.environ["HF_UPGRADE_SOURCE"]).resolve()
if (OLD == ROOT or (OLD / "src/orm").exists() or
        hashlib.sha256((OLD / "src/cmd/shop/main.go").read_bytes()).hexdigest() !=
        "d4016b967068a10ad6f894b155a8556c3b3e1c9a52b87485a10c88c3293bceeb"):
    raise SystemExit("Provide a separate M8 checkout via HF_UPGRADE_SOURCE")
os.environ.update(GOWORK="off", GOTOOLCHAIN="local", M3_DB_PORT="13306")
item = "9900817"
title = "深圳旧商品"


def read(app, expected):
    with subprocess.Popen([app, "serve", "127.0.0.1:0"], stdout=subprocess.PIPE, text=True) as server:
        try:
            if not select.select([server.stdout], [], [], 15)[0]:
                raise TimeoutError("shop HTTP listener")
            host = server.stdout.readline().strip().split()[-1]
            if not host.startswith("127.0.0.1:"):
                raise RuntimeError(host)
            conn = http.client.HTTPConnection(host, timeout=10)
            try:
                conn.request("GET", "/products/" + item)
                response = conn.getresponse()
                body = json.loads(response.read())
                if response.status != expected:
                    raise RuntimeError((expected, response.status, body))
                if expected == 200 and body["data"] != dict(id=item, title=title):
                    raise RuntimeError(body)
            finally:
                conn.close()
        finally:
            server.terminate()
            try:
                server.wait(timeout=10)
            except subprocess.TimeoutExpired:
                server.kill()
                raise
        if server.returncode != 0:
            raise RuntimeError(server.returncode)


def command(*args):
    subprocess.run(args, check=True, timeout=20, stdout=subprocess.DEVNULL)


with tempfile.TemporaryDirectory() as work:
    subprocess.run(["go", "version"], check=True)
    old, current = Path(work) / "m8", Path(work) / "current"
    subprocess.run(["go", "build", "-o", old, "./src/cmd/shop"], cwd=OLD, check=True)
    subprocess.run(["go", "build", "-o", current, "./cmd/shop"], cwd=ROOT, check=True)
    command(old, "products-migrate")
    command(old, "product-put", item, title)
    read(old, 200)
    print("M8 v1: inserted Unicode title and warmed product cache (200)")
    via = os.getenv("HF_M9_SOURCE")
    if via:
        m9 = Path(work) / "m9"
        subprocess.run(["go", "build", "-o", m9, "./src/cmd/shop"], cwd=via, check=True)
        command(m9, "products-migrate")
        read(m9, 200)
        command(m9, "product-delete", item)
        read(m9, 404)
        print("M9 v2: preserved title, then hid the existing product (404)")
    command(current, "products-migrate")
    command(current, "products-migrate")
    if via:
        read(current, 404)
        command(current, "product-restore", item)
        read(current, 200)
        command(current, "product-cache-repair")
        print("M10 v3: preserved tombstone through repeated migration, restored Unicode title, repair available")
    read(current, 200)
    command(current, "product-delete", item)
    read(current, 404)
    # Reproduce the legacy visibility problem in isolation. Never route live
    # traffic to the old process after enabling soft deletion.
    read(old, 200)
    read(current, 404)
    command(current, "product-restore", item)
    read(current, 200)
    print("Current shop: delete 404, M8 still 200, current still 404, restore 200")
