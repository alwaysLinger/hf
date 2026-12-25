"""Run a generated binary from an isolated deployment directory on Linux."""
import argparse
import csv
import hashlib
import http.client
import json
import os
import platform
import shutil
import socket
import subprocess
import threading
import time
from concurrent.futures import ThreadPoolExecutor
from contextlib import ExitStack, contextmanager
from datetime import datetime, timezone
from pathlib import Path

HOST = "127.0.0.1"
KINDS = ("echo", "db", "cache", "job")
PHASES = (
    ("before4", "old", 1, 4, 30), ("before12", "old", 1, 12, 30),
    ("base4", "current", 2, 4, 610), ("base12", "current", 2, 12, 610),
    ("restart4", "current", 3, 4, 610), ("restart12", "current", 3, 12, 610),
    ("offline", "current", 3, 12, 15),
    ("recover4", "current", 3, 4, 610), ("recover12", "current", 3, 12, 610),
    ("rollback4", "rollback", 4, 4, 30), ("rollback12", "rollback", 4, 12, 30),
)
SAMPLE = ("opened", "closed", "active", "goroutines", "heap_bytes", "heap_objects",
          "jobs", "writes", "receipts", "rss_kib", "fds", "user_ticks", "sys_ticks", "threads")


def utc():
    return datetime.now(timezone.utc).isoformat()


def require(ok, message):
    if not ok:
        raise RuntimeError(message)


def free_port():
    with socket.socket() as sock:
        sock.bind((HOST, 0))
        port = sock.getsockname()[1]
        return free_port() if port in (31460, 50002) else port


def docker(*args, quiet=False):
    return subprocess.check_output(["docker", *args], text=True, timeout=180,
                                   stderr=subprocess.DEVNULL if quiet else None).strip()


def container(stack, image, target, options=(), command=()):
    port = free_port()
    cid = docker("run", "-d", "-p", f"{HOST}:{port}:{target}", *options, image, *command)
    stack.callback(docker, "rm", "-fv", cid)
    return cid, str(port)


def wait_ready(port, probe=None):
    for _ in range(120):
        try:
            with socket.create_connection((HOST, int(port)), timeout=1):
                if probe is None or probe():
                    return
        except (OSError, subprocess.CalledProcessError):
            pass
        time.sleep(1)
    raise RuntimeError(f"not ready: {port}")


def sql(cid, query, quiet=False):
    return docker("exec", "-e", "MYSQL_PWD=m3test", cid, "mysql", "-NBr",
                  "-h127.0.0.1", "-um3", "m3test", "-e", query, quiet=quiet)


def redis(cid, *args):
    return docker("exec", cid, "redis-cli", "--raw", *args)


def reconcile(mysql, broker, ids):
    expected = sorted(ids)
    for query in ("SELECT id,executions FROM m39_jobs",
                  "SELECT message_id,completed FROM hf_inbox WHERE subscriber='m39'"):
        rows = sql(mysql, query).splitlines()
        require(sorted(rows) == [i + "\t1" for i in expected], "missing, extra or duplicate ID")
    length = int(redis(broker, "XLEN", "m39:stream"))
    pending = int(redis(broker, "XPENDING", "m39:stream", "m39").splitlines()[0])
    groups = redis(broker, "XINFO", "GROUPS", "m39:stream").splitlines()
    consumers = int(groups[groups.index("consumers") + 1])
    require(length == pending == consumers == 0, "stream or consumers not drained")
    digest = hashlib.sha256("".join(i + "\n" for i in expected).encode()).hexdigest()
    return dict(jobs=len(ids), writes=len(ids), receipts=len(ids), ids_sha256=digest,
                stream_length=length, pending=pending, consumers=consumers)


@contextmanager
def serve(path, build, env, port):
    files = {str(p.relative_to(path)): hashlib.sha256(p.read_bytes()).hexdigest()
             for p in path.rglob("*") if p.is_file()}
    require(files == {"app": build["app_sha256"], **build["config_sha256"]}, "unexpected deployment files")
    with subprocess.Popen(["./app", "serve", f"{HOST}:{port}"], cwd=path, env=env) as proc:
        try:
            for _ in range(150):
                require(proc.poll() is None, "startup failed")
                try:
                    with socket.create_connection((HOST, port), timeout=1):
                        break
                except OSError:
                    time.sleep(.1)
            else:
                raise RuntimeError("startup timed out")
            yield proc
        finally:
            proc.terminate()
            try:
                proc.wait(timeout=10)
            except subprocess.TimeoutExpired:
                proc.kill()
                raise


def measure(client, pid, gc):
    client.request("GET", "/sample?gc=1" if gc else "/sample")
    response = client.getresponse()
    require(response.status == 200, response.status)
    data = json.loads(response.read())
    proc = Path("/proc") / str(pid)
    fields = (proc / "stat").read_text().split()
    status = dict(line.split(":", 1) for line in (proc / "status").read_text().splitlines())
    data.update(user_ticks=int(fields[13]), sys_ticks=int(fields[14]),
                rss_kib=int(status["VmRSS"].split()[0]), threads=int(status["Threads"]),
                fds=len(list((proc / "fd").iterdir())))
    return data


def mix(client, barrier, worker, phase, tick, msg, now):
    barrier.wait(timeout=10)
    start = now()
    times, codes = [], []
    for kind in KINDS:
        begin = time.monotonic_ns()
        client.request("POST", f"/mix/{kind}/{msg}", b"")
        response = client.getresponse()
        body = response.read()
        times.append(max(1, (time.monotonic_ns() - begin) // 1000))
        codes.append(response.status)
        unavailable = phase == "offline" and kind in ("cache", "job")
        expected = (503, b"unavailable") if unavailable else (200, msg.encode())
        require((response.status, body) == expected, (kind, msg, response.status, body[:200]))
    return [phase, tick, worker, start, *times, *codes]


def run(mode, dist, output):
    build = json.loads((dist / "build.json").read_text())
    output.mkdir(parents=True)
    shutil.copyfile(dist / "build.json", output / "build.json")
    with ExitStack() as stack:
        def table(name, header):
            f = stack.enter_context((output / name).open("w", newline="", buffering=1))
            writer = csv.writer(f, lineterminator="\n")
            writer.writerow(header)
            return writer

        latency = table("latency.csv", ["phase", "tick", "worker", "start_ms",
                                       *(k + "_us" for k in KINDS), *(k + "_code" for k in KINDS)])
        samples = table("samples.csv", ["phase", "tick", "mono_ms", *SAMPLE])
        mysql, sql_port = container(stack, "mysql:8.4", 3306, (
            "-e", "MYSQL_RANDOM_ROOT_PASSWORD=yes", "-e", "MYSQL_DATABASE=m3test",
            "-e", "MYSQL_USER=m3", "-e", "MYSQL_PASSWORD=m3test"))
        broker, cache_port = container(stack, "redis:8.0", 6379, command=(
            "redis-server", "--appendonly", "yes", "--appendfsync", "everysec"))
        wait_ready(sql_port, lambda: sql(mysql, "SELECT 1", quiet=True) == "1")
        wait_ready(cache_port, lambda: redis(broker, "PING") == "PONG")
        env = dict(M39_MYSQL_PORT=sql_port, M39_REDIS_PORT=cache_port, GOMAXPROCS="2")
        info = dict(mode=mode, platform=platform.system() + "/" + platform.machine(),
                    images=[docker("inspect", "-f", "{{.Image}}", cid) for cid in (mysql, broker)],
                    gomaxprocs=2, clock_ticks=os.sysconf("SC_CLK_TCK"), phases=[], drains=[],
                    checkpoints=[], started_utc=utc())
        zero = time.monotonic_ns()

        def now():
            return (time.monotonic_ns() - zero) // 1_000_000

        ids = []
        pool = stack.enter_context(ThreadPoolExecutor(max_workers=12))
        for boot, stage in enumerate(("old", "current", "current", "rollback"), 1):
            path = dist / stage
            port = free_port()
            opened = 0
            with serve(path, build["stages"][stage], env, port) as proc:
                monitor = http.client.HTTPConnection(HOST, port, timeout=10)
                for index, (name, _, sequence, workers, duration) in enumerate(PHASES):
                    if boot != sequence:
                        continue
                    if name == "offline":
                        info["checkpoints"].append(reconcile(mysql, broker, ids))
                        if mode == "control":
                            name = "online15"
                    online = name != "offline"
                    if not online:
                        docker("stop", broker)
                        with socket.socket() as sock:
                            sock.settimeout(2)
                            require(sock.connect_ex((HOST, int(cache_port))) != 0, "Redis still listening")
                    seconds = 2 if mode == "smoke" else duration
                    print(utc(), build["go"], name, seconds, flush=True)
                    clients = [http.client.HTTPConnection(HOST, port, timeout=12) for _ in range(workers)]
                    start = now()
                    for tick in range(seconds + 1):
                        time.sleep(max(0, (start + tick * 1000 - now()) / 1000))
                        if tick == seconds:
                            for client in clients:
                                client.close()
                            time.sleep(.05)
                        if tick % 10 == 0 or tick == seconds:
                            sample = measure(monitor, proc.pid, tick in (0, seconds))
                            require(sample["opened"] == sample["closed"] == opened and sample["active"] == 0, sample)
                            require(sample["jobs"] == sample["writes"] == sample["receipts"] == len(ids), sample)
                            samples.writerow([name, tick, now(), *(sample[k] for k in SAMPLE)])
                        if tick == seconds:
                            break
                        gate = threading.Barrier(workers)
                        batch = []
                        for worker, client in enumerate(clients):
                            msg = f"p{index}-{tick:06d}-{worker:02d}"
                            batch.append(pool.submit(mix, client, gate, worker, name, tick, msg, now))
                            if online:
                                ids.append(msg)
                        for task in batch:
                            latency.writerow(task.result())
                        opened += workers * len(KINDS)
                    info["phases"].append(dict(name=name, stage=stage, boot=boot, workers=workers,
                                               seconds=seconds, start_ms=start, end_ms=now(), redis=online))
                    if not online:
                        docker("start", broker)
                        wait_ready(cache_port, lambda: redis(broker, "PING") == "PONG")
                    if name in ("offline", "online15"):
                        time.sleep(1.5)
                        state = reconcile(mysql, broker, ids)
                        if not online:
                            require(state == info["checkpoints"][-1], "Redis restart mismatch")
                monitor.close()
            drain = path / "drain.json"
            result = json.loads(drain.read_text())
            require(proc.returncode == 0 and result == dict(opened=opened, closed=opened, active=0, resources=0), result)
            drain.unlink()
            info["drains"].append(dict(boot=boot, exit_code=proc.returncode, **result))
            info["checkpoints"].append(reconcile(mysql, broker, ids))
        info["database"] = info["checkpoints"][-1]
        info["finished_utc"] = utc()
        (output / "run.json").write_text(json.dumps(info, sort_keys=True, indent=2) + "\n")
        print(utc(), build["go"], mode, "finished", len(ids), "verified jobs", flush=True)


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("mode", choices=("smoke", "full", "control"))
    parser.add_argument("dist", type=Path)
    parser.add_argument("output", type=Path)
    args = parser.parse_args()
    run(args.mode, args.dist.resolve(), args.output.resolve())
