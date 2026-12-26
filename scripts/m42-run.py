"""Run a matched pool crossover on one installed service, then probe routing skew."""
import argparse
import csv
from concurrent.futures import ThreadPoolExecutor
from contextlib import ExitStack
import hashlib
import http.client
import json
import os
from pathlib import Path
import platform
import runpy
import shutil
import socket
import threading
import time

from m41_persistence import snapshot, validate

prior = runpy.run_path(str(Path(__file__).with_name("m41-run.py")))
base = prior["base"]
docker, redis, sql, require = (base[k] for k in ("docker", "redis", "sql", "require"))
HOST = "127.0.0.1"

# Balanced sequences of four adjacent bursts. Zero selects Go's default pool.
ORDERS = ((0, 4, 12, 8), (4, 8, 0, 12), (8, 12, 4, 0), (12, 0, 8, 4))
GRID = [(n, cap, hot) for n in (1, 4, 8, 16, 32) for cap in (4, 8) for hot in (False, True)]


def schedule(reverse, smoke):
    for cycle in range(4):
        middle = "offline" if ((cycle in (0, 3)) != reverse) else "online"
        for phase, seconds in (("pre12", 360), (middle, 12), ("post4", 180), ("post12", 360)):
            yield cycle, phase, 4 if smoke else seconds, 4 if phase == "post4" else 12
    yield 4, "grid", 20 if smoke else 800, 12


def mode(cycle, window, tick, worker, reverse):
    # Each group uses the same set of routing keys, even when message IDs differ.
    if window == "grid":
        batch, i = divmod(tick, len(GRID))
        if (batch % 2) ^ reverse:
            i = len(GRID) - i - 1
        count, cap, hot = GRID[(i + (batch//2)*7) % len(GRID)]
    else:
        batch, i = divmod(tick, 4)
        order = ORDERS[(batch + cycle) % 4]
        count, cap, hot = 16, order[3-i if reverse else i], False
    route = "shop-hot" if hot and worker < 9 else f"shop-{batch:06d}-{worker:02d}"
    return f"{count}/{cap}/{route}"


# Match the complete set of expected streams, including idle groups after restart.
CHECK = """
local slots={}
for i=1,63 do
 local k='m42:'..i
 if redis.call('EXISTS',k)==1 then
  if redis.call('XLEN',k)~=0 or #redis.call('XINFO','GROUPS',k)~=1 or
     redis.call('XPENDING',k,'m39')[1]~=0 or #redis.call('XINFO','CONSUMERS',k,'m39')~=0 then return 'busy' end
  slots[#slots+1]=i
 end
 if redis.call('ZCARD',k..'|due')~=0 or redis.call('ZCARD',k..'|dead')~=0 then return 'queued' end
end
return table.concat(slots,',')
"""


def reconcile(mysql, broker, ids, slots):
    ordered = sorted(ids)
    require(len(set(ordered)) == len(ordered), "duplicate input")
    for query in ("SELECT id,executions FROM m39_jobs",
                  "SELECT message_id,completed FROM hf_inbox WHERE subscriber='m39'"):
        require(sorted(sql(mysql, query).splitlines()) == [i + "\t1" for i in ordered], "ledger mismatch")
    require(redis(broker, "EVAL", CHECK, "0") == ",".join(map(str, sorted(slots))), "stream mismatch")
    return dict(committed=len(ids), receipts=len(ids), writes=len(ids), slots=sorted(slots),
                pending=0, retained=0, consumers=0, due=0, dead=0,
                ids_sha256=hashlib.sha256("".join(i+"\n" for i in ordered).encode()).hexdigest())


def limits():
    root = Path("/sys/fs/cgroup")
    return {k: (root/k).read_text().strip() if (root/k).is_file() else None
            for k in ("cpu.max", "memory.max", "cpuset.cpus.effective")}


def counters():
    # Whole cgroup, not a per-process I/O measurement. Optional on hosted runners.
    root = Path("/sys/fs/cgroup")
    data = {}
    if (root/"cpu.stat").is_file():
        for line in (root/"cpu.stat").read_text().splitlines():
            key, value = line.split()
            if key in ("usage_usec", "nr_throttled", "throttled_usec"):
                data[key] = int(value)
    if (root/"io.stat").is_file():
        for line in (root/"io.stat").read_text().splitlines():
            for pair in line.split()[1:]:
                key, value = pair.split("=")
                if key in ("rbytes", "wbytes"):
                    data[key] = data.get(key, 0) + int(value)
    return data


def run(dist, output, smoke):
    output.mkdir(parents=True)
    shutil.copyfile(dist/"build.json", output/"build.json")
    build = json.loads((dist/"build.json").read_text())
    reverse = build["go"] == "go1.27.0"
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
        images = [docker("inspect", "-f", "{{.Image}}", c) for c in (mysql, broker)]
        info = dict(mode="smoke" if smoke else "full", gomaxprocs=2, started=base["utc"](), images=images,
                    limits=limits(), platform=platform.system()+"/"+platform.machine(),
                    clock_ticks=os.sysconf("SC_CLK_TCK"), mysql=settings, windows=[], ledger=[])
        env = dict(M39_MYSQL_PORT=sql_port, M39_REDIS_PORT=cache_port, GOMAXPROCS="2")
        port = base["free_port"]()
        zero = time.monotonic_ns()

        def now():
            return (time.monotonic_ns()-zero)//1_000_000

        def save():
            (output/"run.json").write_text(json.dumps(info, sort_keys=True, indent=2)+"\n")

        writer = csv.writer(stack.enter_context((output/"latency.csv").open("w", newline="", buffering=1)),
                            lineterminator="\n")
        writer.writerow(prior["HEADER"].split(","))
        pool = stack.enter_context(ThreadPoolExecutor(max_workers=12))
        ids, slots, calls = [], set(), 0
        with base["serve"](dist/"service", build, env, port) as proc:
            monitor = http.client.HTTPConnection(HOST, port, timeout=15)
            for cycle, window, seconds, workers in schedule(reverse, smoke):
                offline = window == "offline"
                if offline:
                    docker("stop", broker)
                    with socket.socket() as sock:
                        sock.settimeout(2)
                        require(sock.connect_ex((HOST, int(cache_port))) != 0, "Redis still listening")
                before = None if offline else snapshot(broker)
                clients = [http.client.HTTPConnection(HOST, port, timeout=12) for _ in range(workers)]
                print(base["utc"](), build["go"], cycle, window, seconds, flush=True)
                start, samples = now(), []
                for tick in range(seconds+1):
                    time.sleep(max(0, (start + tick*1000 - now()) / 1000))
                    if tick == seconds:
                        for client in clients:
                            client.close()
                        time.sleep(.05)
                    if tick % 20 == 0 or tick == seconds:
                        s = base["measure"](monitor, proc.pid, tick in (0, seconds))
                        require(s["opened"] == s["closed"] == calls and s["active"] == 0, s)
                        require(s["jobs"] == s["writes"] == s["receipts"] == len(ids), s)
                        require(all(p["InUse"] == 0 for p in s["pools"].values()), "busy database")
                        samples.append(dict(tick=tick, at_ms=now(), cgroup=counters(), **s))
                    if tick == seconds:
                        break
                    gate = threading.Barrier(workers)
                    futures = [pool.submit(prior["mix"], c, gate, now, f"c{cycle}", window, tick, i,
                                           mode(cycle, window, tick, i, reverse)) for i, c in enumerate(clients)]
                    for future in futures:
                        key, row = future.result()
                        writer.writerow(row)
                        if not offline:
                            ids.append(key)
                            slots.add(row[-5])
                    calls += 4*workers
                end = now()
                after = None if offline else snapshot(broker, probe=True)
                if offline:
                    docker("start", broker)
                    base["wait_ready"](cache_port, lambda: redis(broker, "PING") == "PONG")
                else:
                    validate(before, after, "everysec")
                info["windows"].append(dict(cycle=cycle, window=window, start_ms=start, end_ms=end, seconds=seconds,
                                            workers=workers, before=before, after=after, samples=samples))
                if window in ("offline", "online"):
                    time.sleep(1.5)
                if window != "post4":
                    info["ledger"].append(reconcile(mysql, broker, ids, slots))
                save()
            monitor.close()
        path = dist/"service/drain.json"
        info["drain"] = json.loads(path.read_text())
        path.unlink()
        require(proc.returncode == 0 and info["drain"] == dict(opened=calls, closed=calls, active=0, closed_resources=True),
                info["drain"])
        info["ledger"].append(reconcile(mysql, broker, ids, slots))
        info["finished"] = base["utc"]()
        require(info["limits"] == limits(), "resource limits changed")
        save()
        print(info["finished"], len(ids), "verified IDs", calls, "requests", flush=True)


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("mode", choices=("smoke", "full"))
    parser.add_argument("dist", type=Path)
    parser.add_argument("output", type=Path)
    args = parser.parse_args()
    run(args.dist.resolve(), args.output.resolve(), args.mode == "smoke")
