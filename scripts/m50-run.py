"""Controlled unread replies. Only disposable Redis containers and loopback are used."""
import argparse
from contextlib import ExitStack, nullcontext
import fcntl
import json
from pathlib import Path
import platform
import runpy
import shutil
import socket
import struct
import tempfile
import termios
import time

import m49_watch
import m50_load
import m50_probe
from m50_study import BASE, MS, PROTOCOL, batches, check, check_slot, replay, schedule, sources

prior = runpy.run_path(str(Path(__file__).with_name("m43-run.py")))
base = prior["base"]
PING, PONG = b"*1\r\n$4\r\nPING\r\n", b"+PONG\r\n"


def wait_until(deadline):
    remaining = deadline-time.monotonic_ns()
    if remaining > 0:
        time.sleep(remaining/1e9)


def pending(client):
    return struct.unpack("=i", fcntl.ioctl(client, termios.FIONREAD, bytes(4)))[0]


def event(client, due, seq, hold, phase):
    wait_until(due)
    row = dict(seq=seq, due=due, hold_ms=hold, phase_ms=phase, before=pending(client))
    check(row["before"] == 0, "reply carried into another batch")
    row["sent"] = time.monotonic_ns()
    check_slot(row["sent"], due, phase)
    client.sendall(PING)
    # A timed socket may return a partial TCP segment even with MSG_WAITALL.
    while True:
        prefix = client.recv(len(PONG), socket.MSG_PEEK)
        check(prefix and PONG.startswith(prefix), "unexpected PING reply")
        if prefix == PONG:
            break
        check(time.monotonic_ns()-row["sent"] < 2_000*MS, "incomplete reply")
        time.sleep(.0001)
    row["queued"] = pending(client)
    row["start"], row["start_wall"] = time.monotonic_ns(), time.time_ns()
    wait_until(row["start"]+hold*MS)
    row["stop"], row["stop_wall"] = time.monotonic_ns(), time.time_ns()
    row["pending"] = pending(client)
    reply = client.recv(len(PONG))
    check(row["queued"] == row["pending"] == len(PONG) and reply == PONG, "reply changed during hold")
    row["read"], row["drained"] = len(reply), pending(client)
    row["idle"], row["idle_wall"] = time.monotonic_ns(), time.time_ns()
    wait_until(row["idle"]+20*MS)
    row["end"], row["end_wall"] = time.monotonic_ns(), time.time_ns()
    row["after"] = pending(client)
    check(row["drained"] == row["after"] == 0, "unread data in empty control")
    return row


def trial(folder, index, sync, mode, smoke, inputs):
    cases = batches(smoke)
    duration = 500*len(cases)
    data = dict(index=index, sync=sync, mode=mode, smoke=smoke, base=BASE, protocol=PROTOCOL, sources=inputs)
    with ExitStack() as stack:
        cid, port = base["container"](stack, "redis:8.0", 6379, command=(
            "redis-server", "--save", "", "--appendonly", "yes", "--appendfsync", "everysec"))
        port = int(port)
        base["wait_ready"](port, lambda: base["redis"](cid, "PING") == "PONG")

        def server():
            info = base["redis"](cid, "INFO", "server")
            return dict(line.split(":", 1) for line in info.splitlines() if ":" in line)

        def config():
            return json.loads(base["docker"]("exec", cid, "redis-cli", "--json", "CONFIG", "GET",
                                             "appendonly", "appendfsync", "save"))

        identity = server()
        data["server"] = identity["run_id"]
        data["system"] = dict(image=base["docker"]("inspect", "-f", "{{.Image}}", cid),
                              redis=identity["redis_version"], config=config(), disk=prior["hardware"](),
                              limits=prior["last"]["limits"](), arch=platform.machine())
        client = stack.enter_context(socket.create_connection(("127.0.0.1", port), timeout=3))
        data["client"] = client.getsockname()[1]
        m50_load.ping(client)
        trace = folder/"observer.csv"
        observer = {"A": nullcontext(), "B": m49_watch.watch(trace, port),
                    "C": m50_probe.watch(trace, client)}[mode]
        with m50_load.workload(folder, port, duration, sync) as (background, report), observer as probe:
            check(report["ping_port"] != data["client"], "reference shares target port")
            data["initial"] = prior["system"]()
            data["begin"], data["opened"] = time.monotonic_ns(), time.time_ns()
            anchor = data["anchor"] = data["begin"]+200*MS
            if probe:
                probe.align(anchor)
            background(anchor)
            data["events"] = [event(client, anchor+(n*500+phase)*MS, n, hold, phase)
                              for n, (hold, phase) in enumerate(cases)]
            wait_until(anchor+duration*MS)
            data["finish"], data["closed"] = time.monotonic_ns(), time.time_ns()
            data["final"] = prior["system"]()
        data["workload"] = report
        check(server()["run_id"] == data["server"] and config() == data["system"]["config"],
              "server restarted or configuration changed")
    (folder/"run.json").write_text(json.dumps(data, sort_keys=True, indent=2)+"\n")


def collect(target, smoke):
    inputs = sources(smoke)
    check(not target.exists() and not target.is_symlink(), "destination already exists")
    raw = target/"raw"
    raw.mkdir(parents=True)
    for index, (sync, mode) in enumerate(schedule(smoke)):
        print(f"trial {index} sync={sync} observer={mode}", flush=True)
        with tempfile.TemporaryDirectory(dir="/dev/shm") as temp:
            try:
                trial(Path(temp), index, sync, mode, smoke, inputs)
            finally:
                shutil.copytree(temp, raw/f"run{index:02}")
    result = replay(raw, smoke)
    (target/"summary.json").write_text(json.dumps(result, sort_keys=True, indent=2)+"\n")
    print("M50", "smoke only" if smoke else "fixture qualification", result["qualified"])


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("mode", choices=("smoke", "full"))
    parser.add_argument("new_folder", type=Path)
    args = parser.parse_args()
    collect(args.new_folder, args.mode == "smoke")
