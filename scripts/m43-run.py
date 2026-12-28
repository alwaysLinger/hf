"""Paced, non-overlapping crossover on one disposable MySQL and Redis pair."""
import argparse
import csv
import http.client
import json
import os
from pathlib import Path
import platform
import runpy
import secrets
import select
import shutil
import socket
import subprocess
import tempfile
import threading
import time
from concurrent.futures import ThreadPoolExecutor
from contextlib import ExitStack, contextmanager

from m41_persistence import snapshot, validate

last = runpy.run_path(str(Path(__file__).with_name("m42-run.py")))
base, prior = last["base"], last["prior"]
docker, redis, sql, require = (base[k] for k in ("docker", "redis", "sql", "require"))
HOST = "127.0.0.1"
ARMS = ("old", "new")
IO = ("wait/io/file/sql/binlog", "wait/io/file/innodb/innodb_log_file")
BURST = ("cycle,window,tick,position,arm,profile,start_ms,end_ms,events,"
         "bin_count,bin_ps,bin_max_ps,redo_count,redo_ps,redo_max_ps,"
         "gc,pause_ns,scheduled,slow,pool_waits,pool_ns,idle_closed,cpu_us,throttles,throttled_us,"
         "writes,sectors,write_ms,busy_ms,flushes,flush_ms")
REQUEST = prior["HEADER"] + ",until_begin_ns,begin_ns,body_ns,prepares"


def schedule(reverse, smoke):
    for i in range(6):
        middle = "offline" if (i in (0, 3, 4)) != reverse else "online"
        for phase, duration in (("pre12", 270), (middle, 8), ("post4", 60), ("post12", 270)):
            yield i, phase, 4 if smoke else duration, 4 if phase == "post4" else 12
    yield 6, "hot", 4 if smoke else 240, 12


def batches(cycle, tick, reverse):
    # Each four-tick block exercises both lead orders for each SQL pool.
    if cycle == 6:
        pair = [("new", 8), ("new", 9)]
        swap = tick % 2
    else:
        cap = 8 if (tick+cycle) % 2 else 0
        pair = [("old", cap), ("new", cap)]
        swap = (tick//2 + tick + cycle) % 2
    return pair[::-1] if bool(swap) != reverse else pair


def hardware():
    disk = Path("/sys/block/vda")
    return {k: (disk/k).read_text().strip() for k in (
        "dev", "size", "queue/logical_block_size", "queue/physical_block_size",
        "queue/rotational", "queue/scheduler", "queue/write_cache")} if disk.is_dir() else None


def system():
    cg = last["counters"]()
    disk = Path("/sys/block/vda/stat")
    fields = list(map(int, disk.read_text().split())) if disk.is_file() else []
    return [cg.get(k, 0) for k in ("usage_usec", "nr_throttled", "throttled_usec")] + [
        fields[i] if i < len(fields) else 0 for i in (4, 6, 7, 9, 15, 16)]


@contextmanager
def instrument(cid):
    # The root password is generated for this container only. Never export
    # it to the service, command line, log, or measurement directory.
    cmd = ["docker", "exec", "-i", cid, "sh", "-c",
           'MYSQL_PWD="$MYSQL_ROOT_PASSWORD" exec mysql --unbuffered -NBr -uroot m3test']
    with subprocess.Popen(cmd, stdin=subprocess.PIPE, stdout=subprocess.PIPE, text=True) as p:
        def query(statement):
            p.stdin.write(statement + ";\n")
            p.stdin.flush()
            require(select.select([p.stdout], [], [], 15)[0], "MySQL probe timeout")
            result = p.stdout.readline().strip()
            require(result, "missing MySQL probe answer")
            return [int(n) for n in result.split()]

        def reset():
            require(query("TRUNCATE performance_schema.events_waits_history_long; SELECT 1") == [1],
                    "cannot reset wait history")

        def collect():
            metrics = ["COUNT(*)"]
            for event in IO:
                match = f"EVENT_NAME='{event}' AND OPERATION='sync'"
                metrics += [f"COALESCE({func}(IF({match},{value},0)),0)"
                            for func, value in (("SUM", "1"), ("SUM", "TIMER_WAIT"), ("MAX", "TIMER_WAIT"))]
            result = query("SELECT " + ",".join(metrics) + " FROM performance_schema.events_waits_history_long")
            require(len(result) == 7 and result[0] < 4096, "MySQL history overflow")
            return result

        try:
            require(query("UPDATE performance_schema.setup_instruments SET ENABLED='NO',TIMED='NO' "
                          f"WHERE NAME LIKE 'wait/%' AND NAME NOT IN {IO}; "
                          "UPDATE performance_schema.setup_consumers SET ENABLED='YES' "
                          "WHERE NAME IN ('events_waits_current','events_waits_history_long'); "
                          "SELECT COUNT(*) FROM performance_schema.setup_instruments "
                          f"WHERE NAME IN {IO} AND ENABLED='YES' AND TIMED='YES'") == [2], "missing sync probes")
            yield reset, collect
        finally:
            p.stdin.close()
            p.wait(timeout=10)


def counters(monitor, cap):
    monitor.request("GET", "/counters")
    response = monitor.getresponse()
    data = json.loads(response.read())
    require(response.status == 200, "counter endpoint")
    pool = data["pools"][str(cap)]
    require(pool["InUse"] == 0 and pool["MaxOpenConnections"] == min(cap, 8), "pool busy or misconfigured")
    return [data[k] for k in ("gc", "pause_ns", "scheduled", "slow")] + [
        pool[k] for k in ("WaitCount", "WaitDuration", "MaxIdleClosed")] + system()


class Client(http.client.HTTPConnection):
    def getresponse(self):
        response = super().getresponse()
        self.sql = response.getheader("X-SQL")
        return response


def request(client, gate, now, trial, window, tick, worker, cap):
    key = "shop-hot" if window == "hot" and worker < 9 else f"shop-{tick//2:06d}-{worker:02d}"
    mid, row = prior["mix"](client, gate, now, trial, window, tick, worker, f"16/{cap}/{key}")
    if window == "offline":
        require(client.sql is None, "transaction while Redis offline")
        return mid, row + [0]*4
    parts = list(map(int, client.sql.split(",")))
    require(len(parts) == 4 and min(parts[:3]) > 0 and parts[-1] == (0 if cap == 9 else 4),
            (mid, "unexpected SQL protocol", parts))
    return mid, row + parts



def socket_mount(stack):
    # Only share the empty child of a private directory. The setgid bit
    # keeps the socket accessible to the host group without world access.
    parent = Path(stack.enter_context(tempfile.TemporaryDirectory(dir="/tmp")))
    shared = parent/"socket"
    shared.mkdir()
    shared.chmod(0o2770)
    gid = str(shared.stat().st_gid)
    return (str(shared/"redis.sock"),
            ("--user", "redis", "--group-add", gid, "--mount", f"type=bind,source={shared},target=/local"),
            ("--unixsocket", "/local/redis.sock", "--unixsocketperm", "770"))


def execute(dist, output, smoke, transport=False, *, timeline=None, experiment=None):
    arms = ("tcp", "unix") if transport else ARMS
    if experiment is not None:
        require(timeline is None, "multiple observers")
        timeline = experiment
    if timeline:
        require(not transport, "incompatible experiments")
        arms = timeline.names
    else:
        output.mkdir(parents=True)
    client_type = timeline.client if timeline else Client
    builds = {}
    for arm in arms:
        path = output/(arm+".json")
        shutil.copyfile(dist/arm/"build.json", path)
        builds[arm] = json.loads(path.read_bytes())
    version = builds[arms[-1]]["go"]
    reverse = version == "go1.27.0"
    with ExitStack() as stack:
        envname = "MYSQL_ROOT_PASSWORD"
        saved = os.environ.get(envname)
        try:
            os.environ[envname] = secrets.token_hex(24)
            mysql, dbport = base["container"](stack, "mysql:8.4", 3306, (
                "-e", envname, "-e", "MYSQL_DATABASE=m3test", "-e", "MYSQL_USER=m3", "-e", "MYSQL_PASSWORD=m3test"),
                ("--performance-schema-events-waits-history-long-size=4096",))
        finally:
            if saved is None:
                del os.environ[envname]
            else:
                os.environ[envname] = saved
        sockpath, mount, listen = socket_mount(stack) if transport else (None, (), ())
        broker, rport = base["container"](stack, "redis:8.0", 6379, mount, command=(
            "redis-server", "--appendonly", "yes", "--appendfsync", "everysec",
            "--auto-aof-rewrite-percentage", "0", "--latency-monitor-threshold", "1", *listen))
        base["wait_ready"](dbport, lambda: sql(mysql, "SELECT 1", quiet=True) == "1")
        base["wait_ready"](rport, lambda: redis(broker, "PING") == "PONG")
        settings = sql(mysql, "SELECT VERSION(),@@innodb_flush_log_at_trx_commit,@@sync_binlog,@@log_bin,"
                              "@@performance_schema_events_waits_history_long_size").split()
        require(settings[1:] == ["1", "1", "1", "4096"], "unexpected MySQL configuration")
        if transport:
            require(Path(sockpath).is_socket() and os.access(sockpath, os.W_OK), "unavailable private Redis socket")
        reset, collect = stack.enter_context(instrument(mysql))
        info = dict(mode="smoke" if smoke else "full", gomaxprocs=2, started=base["utc"](), mysql=settings,
                    limits=last["limits"](), disk=hardware(), platform=platform.system()+"/"+platform.machine(),
                    clock_ticks=os.sysconf("SC_CLK_TCK"), windows=[], ledger=[], drains={},
                    images=[docker("inspect", "-f", "{{.Image}}", c) for c in (mysql, broker)])
        require(smoke or (info["disk"] and info["limits"]["cpu.max"] == "400000 100000" and
                          info["limits"]["memory.max"] == "34359738368"), "full run requires fixed resource limits")
        env = dict(M39_MYSQL_PORT=dbport, M39_REDIS_PORT=rport, GOMAXPROCS="2")
        zero = time.monotonic_ns()

        def now():
            return (time.monotonic_ns()-zero)//1_000_000

        def table(name, fields):
            f = stack.enter_context((output/name).open("w", newline="", buffering=1))
            writer = csv.writer(f, lineterminator="\n")
            writer.writerow(fields.split(","))
            return writer

        def save():
            (output/"run.json").write_text(json.dumps(info, sort_keys=True, indent=2)+"\n")

        latency = table("latency.csv", REQUEST)
        bursts = table("bursts.csv", BURST)
        pool = stack.enter_context(ThreadPoolExecutor(max_workers=12))
        ids, slots = [], set()
        calls = dict.fromkeys(arms, 0)
        procs, monitors, ports = {}, {}, {}
        with ExitStack() as apps:
            for arm in arms:
                port = ports[arm] = base["free_port"]()
                if transport:
                    env = dict(env, M43_NETWORK=arm, M43_SOCKET=sockpath)
                settings_env = dict(env, **timeline.environment(arm)) if timeline else env
                procs[arm] = apps.enter_context(base["serve"](dist/arm/"service", builds[arm], settings_env, port))
                monitors[arm] = http.client.HTTPConnection(HOST, port, timeout=15)
                apps.callback(monitors[arm].close)

            phases = [(6, "hot", 4 if smoke else 240, 12)] if transport else schedule(reverse, smoke)
            if experiment is not None:
                phases = experiment.plan(phases)
            for cycle, window, seconds, workers in phases:
                if timeline and window == "hot":
                    break
                offline = window == "offline"
                if offline:
                    docker("stop", broker)
                    with socket.socket() as sock:
                        sock.settimeout(2)
                        require(sock.connect_ex((HOST, int(rport))) != 0, "Redis still listening")
                before = None if offline else snapshot(broker)
                if experiment is not None:
                    probes = apps.enter_context(ExitStack())
                    probes.enter_context(experiment.watch(window, rport, zero, broker))
                clients = {arm: [client_type(HOST, ports[arm], timeout=15) for _ in range(workers)] for arm in arms}
                print(base["utc"](), version, cycle, window, seconds, flush=True)
                start, samples = now(), []
                if hasattr(experiment, "align"):
                    experiment.align(zero + start*1_000_000, procs)
                for tick in range(seconds+1):
                    time.sleep(max(0, (start + tick*1000 - now()) / 1000))
                    if tick == seconds:
                        for group in clients.values():
                            for client in group:
                                client.close()
                        time.sleep(.05)
                    if tick % 20 == 0 or tick == seconds:
                        for arm in arms:
                            s = base["measure"](monitors[arm], procs[arm].pid, tick in (0, seconds))
                            require(s["opened"] == s["closed"] == calls[arm] and s["active"] == 0, s)
                            require(s["jobs"] == s["writes"] == s["receipts"] == len(ids), s)
                            samples.append(dict(tick=tick, arm=arm, at_ms=now(), **s))
                    if tick == seconds:
                        break
                    pair = (experiment.pair(tick, reverse) if experiment is not None else batches(cycle, tick, reverse))
                    if timeline:
                        pair = [(arms[ARMS.index(name)], cap) for name, cap in pair]
                    if transport:
                        order = arms[::-1] if (tick % 2) ^ reverse else arms
                        pair = [(arm, 8) for arm in order]
                    for pos, (arm, cap) in enumerate(pair):
                        time.sleep(max(0, (start + tick*1000 + pos*500 - now()) / 1000))
                        reset()
                        a = counters(monitors[arm], cap)
                        trial = f"c{cycle}-{arm}-{cap}"
                        gate = threading.Barrier(workers)
                        t0 = now()
                        futures = [pool.submit(request, client, gate, now, trial, window, tick, i, cap)
                                   for i, client in enumerate(clients[arm])]
                        rows = [f.result() for f in futures]
                        t1 = now()
                        b = counters(monitors[arm], cap)
                        sync = collect()
                        bursts.writerow([cycle, window, tick, pos, arm, cap, t0, t1, *sync, *(y-x for x, y in zip(a, b))])
                        if timeline:
                            timeline.capture(arm, offline, clients[arm], rows)
                        for mid, row in rows:
                            latency.writerow(row)
                            if not offline:
                                ids.append(mid)
                                slots.add(row[14])
                        calls[arm] += 4*workers
                end = now()
                if experiment is not None:
                    probes.close()
                after = None if offline else snapshot(broker, probe=True)
                if offline:
                    docker("start", broker)
                    base["wait_ready"](rport, lambda: redis(broker, "PING") == "PONG")
                else:
                    validate(before, after, "everysec")
                info["windows"].append(dict(cycle=cycle, window=window, start_ms=start, end_ms=end, seconds=seconds,
                                            workers=workers, before=before, after=after, samples=samples))
                if window in ("offline", "online"):
                    time.sleep(1.5)
                info["ledger"].append(last["reconcile"](mysql, broker, ids, slots))
                save()
        for arm in arms:
            path = dist/arm/"service/drain.json"
            drain = info["drains"][arm] = json.loads(path.read_bytes())
            path.unlink()
            expected = dict(opened=calls[arm], closed=calls[arm], active=0, closed_resources=True)
            if transport:
                require(drain["dials"] > 0, "transport not exercised")
                expected.update(network=arm, dials=drain["dials"])
            require(procs[arm].returncode == 0 and drain == expected, "drain error")
        info["ledger"].append(last["reconcile"](mysql, broker, ids, slots))
        require(info["limits"] == last["limits"]() and info["disk"] == hardware(), "resource drift")
        info["finished"] = base["utc"]()
        save()
        print(version, len(ids), "verified IDs", sum(calls.values()), "requests", flush=True)


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("mode", choices=("smoke", "full"))
    parser.add_argument("dist", type=Path)
    parser.add_argument("output", type=Path)
    parser.add_argument("--transport", action="store_true")
    args = parser.parse_args()
    execute(args.dist.resolve(), args.output.resolve(), args.mode == "smoke", args.transport)
