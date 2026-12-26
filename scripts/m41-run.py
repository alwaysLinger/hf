"""Match serial and partitioned requests on the same isolated service, one burst per second."""
import argparse
import csv
import hashlib
import http.client
import json
import os
from pathlib import Path
import platform
import runpy
import shutil
import socket
import subprocess
import threading
import time
from concurrent.futures import ThreadPoolExecutor
from contextlib import ExitStack

from m41_persistence import snapshot, validate

base = runpy.run_path(str(Path(__file__).with_name("m39-run.py")))
docker, redis, sql, require = (base[k] for k in ("docker", "redis", "sql", "require"))
HOST = "127.0.0.1"
KINDS = ("echo", "db", "cache", "job")
HEADER = ("trial,window,tick,worker,mode,start_ms,echo_us,db_us,cache_us,job_us,"
          "echo_code,db_code,cache_code,job_code,slot,wait_ns,inbox_ns,commit_ns,ack_ns")


def mix(client, barrier, now, trial, window, tick, worker, mode):
    key = f"{trial}-{window}-{tick:06d}-{worker:02d}"
    barrier.wait(timeout=10)
    start, times, codes = now(), [], []
    for kind in KINDS:
        begin = time.monotonic_ns()
        client.request("POST", f"/mix/{kind}/{key}", b"", {"X-Mode": mode})
        response = client.getresponse()
        body = response.read()
        times.append(max(1, (time.monotonic_ns() - begin) // 1000))
        codes.append(response.status)
        offline = window == "offline" and kind in ("cache", "job")
        expected = (503, b"unavailable") if offline else (200, key.encode())
        require((response.status, body) == expected, (key, kind, response.status, body[:120]))
    timing = response.getheader("X-Timing")
    if window == "offline":
        require(not timing, "completed a job during withdrawal")
        parts = [-1, 0, 0, 0, 0]
    else:
        parts = list(map(int, timing.split(",")))
        require(len(parts) == 5 and min(parts[1:]) > 0, (key, parts))
    return key, [trial, window, tick, worker, mode, start, *times, *codes, *parts]


# An empty PEL alone cannot rule out retained tickets or stranded due jobs.
CHECK = """
local used=0
for i=0,16 do
 local k='m41:'..i
 if redis.call('EXISTS',k)==1 then
  if redis.call('XLEN',k)~=0 or #redis.call('XINFO','GROUPS',k)~=1 or
     redis.call('XPENDING',k,'m39')[1]~=0 or #redis.call('XINFO','CONSUMERS',k,'m39')~=0 then return -1 end
  used=used+1
 end
 if redis.call('ZCARD',k..'|due')~=0 or redis.call('ZCARD',k..'|dead')~=0 then return -1 end
end
return used
"""


def reconcile(mysql, broker, ids, slots):
    rows = sorted(ids)
    require(len(set(ids)) == len(ids), "reused business key")
    for query in ("SELECT id,executions FROM m39_jobs",
                  "SELECT message_id,completed FROM hf_inbox WHERE subscriber='m39'"):
        require(sorted(sql(mysql, query).splitlines()) == [i + "\t1" for i in rows], "SQL ledger mismatch")
    require(int(redis(broker, "EVAL", CHECK, "0")) == len(slots), "undrained stream or queue")
    return dict(jobs=len(rows), receipts=len(rows), writes=len(rows), streams=len(slots),
                pending=0, retained=0, consumers=0, due=0, dead=0,
                ids_sha256=hashlib.sha256("".join(i + "\n" for i in rows).encode()).hexdigest())


def trial(name, dist, build, writer, smoke):
    # Fresh services per trial. Only the separate diagnostics change appendfsync.
    with ExitStack() as stack:
        mysql, sql_port = base["container"](stack, "mysql:8.4", 3306, (
            "-e", "MYSQL_RANDOM_ROOT_PASSWORD=yes", "-e", "MYSQL_DATABASE=m3test",
            "-e", "MYSQL_USER=m3", "-e", "MYSQL_PASSWORD=m3test"))
        broker, cache_port = base["container"](stack, "redis:8.0", 6379, command=(
            "redis-server", "--appendonly", "yes", "--appendfsync", "everysec",
            "--auto-aof-rewrite-percentage", "0", "--latency-monitor-threshold", "1"))
        base["wait_ready"](sql_port, lambda: sql(mysql, "SELECT 1", quiet=True) == "1")
        base["wait_ready"](cache_port, lambda: redis(broker, "PING") == "PONG")
        settings = sql(mysql, "SELECT VERSION(),@@innodb_flush_log_at_trx_commit,@@sync_binlog,@@log_bin").split()
        require(settings[1:] == ["1", "1", "1"], "unexpected MySQL durability")
        env = dict(M39_MYSQL_PORT=sql_port, M39_REDIS_PORT=cache_port, GOMAXPROCS="2")
        images = [docker("inspect", "-f", "{{.Image}}", c) for c in (mysql, broker)]
        info = dict(trial=name, started=base["utc"](), images=images, mysql=settings, windows=[], ledger=[])
        port = base["free_port"]()
        zero = time.monotonic_ns()

        def now():
            return (time.monotonic_ns() - zero) // 1_000_000

        pool = stack.enter_context(ThreadPoolExecutor(max_workers=12))
        ids, slots, calls = [], set(), 0
        if name == "diagnostic":
            policies = ["everysec", "no", "no", "everysec"]
            if build["go"] == "go1.26.12":
                policies = ["no", "everysec", "everysec", "no"]
            schedule = [(f"probe{i}", 12, 60, policy) for i, policy in enumerate(policies)]
        else:
            middle = "offline" if name == "outage" else "online"
            schedule = [("pre12", 12, 610, "everysec"), (middle, 12, 16, "everysec"),
                        ("post4", 4, 610, "everysec"), ("post12", 12, 610, "everysec")]

        with base["serve"](dist / "service", build, env, port) as proc:
            monitor = http.client.HTTPConnection(HOST, port, timeout=10)
            for index, (window, workers, seconds, policy) in enumerate(schedule):
                if smoke:
                    seconds = 4
                offline = window == "offline"
                if name == "diagnostic":
                    require(redis(broker, "CONFIG", "SET", "appendfsync", policy) == "OK", "Redis config")
                elif index == 1:
                    info["ledger"].append(reconcile(mysql, broker, ids, slots))
                if offline:
                    docker("stop", broker)
                    with socket.socket() as sock:
                        sock.settimeout(2)
                        require(sock.connect_ex((HOST, int(cache_port))) != 0, "Redis still listening")
                before = None if offline else snapshot(broker)
                clients = [http.client.HTTPConnection(HOST, port, timeout=12) for _ in range(workers)]
                print(base["utc"](), build["go"], name, window, seconds, policy, flush=True)
                start, samples = now(), []
                for tick in range(seconds+1):
                    time.sleep(max(0, (start + tick * 1000 - now()) / 1000))
                    if tick == seconds:
                        for client in clients:
                            client.close()
                        time.sleep(.05)
                    if tick % 10 == 0 or tick == seconds:
                        sample = base["measure"](monitor, proc.pid, tick in (0, seconds))
                        require(sample["opened"] == sample["closed"] == calls and sample["active"] == 0, sample)
                        require(sample["jobs"] == sample["writes"] == sample["receipts"] == len(ids), sample)
                        samples.append(dict(tick=tick, at_ms=now(), **sample))
                    if tick == seconds:
                        break
                    # ABBA pairs keep the modes adjacent, reversing the starting mode by window and Go.
                    serial = (tick % 4 in (0, 3)) ^ bool(index % 2) ^ (build["go"] == "go1.26.12")
                    mode = "serial" if serial else "partitioned"
                    gate = threading.Barrier(workers)
                    futures = [pool.submit(mix, c, gate, now, name, window, tick, i, mode)
                               for i, c in enumerate(clients)]
                    for f in futures:
                        key, row = f.result()
                        writer.writerow(row)
                        if not offline:
                            ids.append(key)
                            slots.add(row[-5])
                    calls += 4 * workers
                end = now()
                after = None if offline else snapshot(broker, probe=True)
                if not offline:
                    validate(before, after, policy)
                info["windows"].append(dict(window=window, start_ms=start, end_ms=end, seconds=seconds,
                                            workers=workers, before=before, after=after, samples=samples))
                if offline:
                    docker("start", broker)
                    base["wait_ready"](cache_port, lambda: redis(broker, "PING") == "PONG")
                if index == 1 and name != "diagnostic":
                    time.sleep(1.5)
                    info["ledger"].append(reconcile(mysql, broker, ids, slots))
            monitor.close()
        path = dist / "service/drain.json"
        info["drain"] = json.loads(path.read_text())
        path.unlink()
        require(proc.returncode == 0 and info["drain"] == dict(opened=calls, closed=calls, active=0, closed_resources=True),
                info["drain"])
        info["ledger"].append(reconcile(mysql, broker, ids, slots))
        info["finished"] = base["utc"]()
        print(info["finished"], name, len(ids), "verified IDs", flush=True)
        return info


def run(mode, dist, output):
    build = json.loads((dist / "build.json").read_text())
    output.mkdir(parents=True)
    shutil.copyfile(dist / "build.json", output / "build.json")
    # A host at the root of a cgroup v2 hierarchy need not expose cpu.max.
    cpu_max = Path("/sys/fs/cgroup/cpu.max")
    info = dict(mode=mode, gomaxprocs=2, platform=platform.system()+"/"+platform.machine(),
                clock_ticks=os.sysconf("SC_CLK_TCK"), cpu_max=cpu_max.read_text().strip() if cpu_max.is_file() else None,
                trials=[])
    order = ["outage", "control"] if build["go"] != "go1.26.12" else ["control", "outage"]
    with (output / "latency.csv").open("w", newline="", buffering=1) as f:
        writer = csv.writer(f, lineterminator="\n")
        writer.writerow(HEADER.split(","))
        for name in [*order, "diagnostic"]:
            info["trials"].append(trial(name, dist, build, writer, mode == "smoke"))
            (output / "run.json").write_text(json.dumps(info, indent=2, sort_keys=True) + "\n")


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("mode", choices=("smoke", "full"))
    parser.add_argument("dist", type=Path)
    parser.add_argument("output", type=Path)
    args = parser.parse_args()
    run(args.mode, args.dist.resolve(), args.output.resolve())
