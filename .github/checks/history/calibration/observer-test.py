"""M53 observer controls. --live uses only private Unix and loopback TCP sockets."""
import argparse
from collections import Counter
from concurrent.futures import ThreadPoolExecutor
from contextlib import ExitStack
from hashlib import sha256
import importlib.util
import json
import os
from pathlib import Path
import re
import runpy
import shutil
import signal
import socket
import tempfile
import time
import unittest
from unittest.mock import patch

import m50_study
import m53_observer as obs
from m50_study import MS, quantiles


def check(ok, reason):
    if not ok:
        raise ValueError("M53 observer: "+reason)


# Repeat the M51 suite against the new collector, including SO_PEERCRED, port
# reuse, cancellation, timeouts, loss of either process, and descriptor release.
spec = importlib.util.spec_from_file_location("observer_tests", Path(__file__).with_name("m51-observer-test.py"))
prior = importlib.util.module_from_spec(spec)
spec.loader.exec_module(prior)
prior.obs = obs


class Replay(prior.Replay):
    def test_preemption_before_scan(self):
        with patch.object(obs.time, "monotonic_ns", side_effect=[1, 2_000_001, 2_000_002, 2_000_004]), \
                patch.object(obs.time, "time_ns", side_effect=[101, 2_000_103]):
            self.assertEqual(obs.stamp(), (2_000_002, 2_000_103, 2_000_004))

    def test_bounded_attempts(self):
        with patch.object(obs.time, "monotonic_ns", side_effect=[1, 100_001, 100_002, 200_002, 200_003, 300_003]), \
                patch.object(obs.time, "time_ns", side_effect=[101, 100_102, 200_103]):
            self.assertEqual(obs.stamp(), (200_003, 200_103, 300_003))

    def test_wall_step_and_per_frame_error(self):
        # A persistent wall jump can fail the whole trial even when all
        # individual scans show perfectly matching spans.
        for row in self.frames[2:]:
            row[1] += 1_000_000
        self.assertEqual(self.read()[2]["max_clock_ns"], 1_000_000)
        for row in self.frames[2:]:
            row[1] += 1
        stats = self.read()[2]
        self.assertEqual(stats["max_clock_ns"], 1_000_001)
        self.assertEqual(stats["max_frame_clock_ns"], 0)
        self.frames[2][4] += 70
        self.assertEqual(self.read()[2]["max_frame_clock_ns"], 70)
        frame = list(obs.clocks(self.root))[2]
        self.assertEqual(frame["error_ns"], 70)
        self.assertEqual(frame["late_ns"], 300)
        self.assertEqual(frame["gap_ns"], 4_000_170)

    def test_window_controls(self):
        trace = [(100, 120, {("detail", 1): (0, 7), ("detail", 2): (0, 0)})]
        self.assertEqual(classify(trace, 100, 120, 1, 7), "hit")
        self.assertEqual(classify(trace, 100, 120, 2, 0), "hit")
        self.assertEqual(classify(trace, 100, 120, 1, 0), "wrong")
        self.assertEqual(classify(trace, 100, 120, 3, 0), "no_frame")
        self.assertEqual(classify(trace, 101, 120, 2, 0), "no_frame")
        self.assertEqual(classify(trace, 100, 119, 2, 0), "no_frame")

    def test_all_controls_required(self):
        for kind, size in REQUIRED.items():
            for issue in ("wrong", "no_frame", "clock", "phase"):
                counts = {k: Counter(hit=n) for k, n in REQUIRED.items()}
                require_pool(counts)
                counts[kind] = Counter(hit=size-1, **{issue: 1})
                with self.assertRaisesRegex(ValueError, kind):
                    require_pool(counts)


class Loopback(prior.Loopback):
    def test_observer_pause(self):
        client, server = self.pair()
        with obs.watch(self.root) as observer:
            channel = self.register(observer, client)
            pid = observer.proc.pid
            os.kill(pid, signal.SIGSTOP)
            try:
                os.waitpid(pid, os.WUNTRACED)
                server.sendall(prior.PONG)
                self.assertEqual(client.recv(7), prior.PONG)
                start = time.time_ns()
                time.sleep(.04)
                end = time.time_ns()
            finally:
                os.kill(pid, signal.SIGCONT)
            time.sleep(.04)
            prior.unregister(channel)
        trace, _, stats = obs.read(self.root)
        self.assertFalse(obs.inside(trace, start, end, "detail", 1))
        self.assertGreaterEqual(stats["missed"], 8)
        # SIGSTOP can arrive either between scans or while one is in progress.
        self.assertGreaterEqual(max(stats["max_mono_gap_ns"], stats["max_span_ns"]), 40_000_000)

    def test_concurrent_close(self):
        pairs = [self.pair() for _ in range(4)]
        with obs.watch(self.root) as observer:
            channels = [self.register(observer, c, i) for i, (c, _) in enumerate(pairs, 1)]
            with ThreadPoolExecutor(max_workers=len(pairs)) as pool:
                list(pool.map(prior.unregister, channels))
        for client, server in pairs:
            client.close()
            self.assertEqual(server.recv(1), b"")
        self.assertEqual(len(obs.read(self.root)[1]), 4)

POOL_SIZE = 3
# For each hold, schedule the four 1 ms phases of the 4 ms grid.
# Round-robin ownership traverses all three sockets for each phase.
CASES = [(hold, phase) for hold in (20, 30, 50) for phase in (20, 21, 22, 23)]
REQUIRED = dict(unread=len(CASES), empty=len(CASES), other=len(CASES)*(POOL_SIZE-1))
ORDER = ("AHPW", "WPHA", "AHPW", "WPHA")
SLOTS = 128
SOCKETS = 24


def register(stack, observer, clients):
    channels = []
    for gen, client in enumerate(clients, 1):
        channel = stack.enter_context(prior.connect(observer.path))
        prior.send(channel, prior.request(client, gen), client)
        check(channel.recv(16) == b"ok", "registration failed")
        channels.append(channel)
    return channels


def release(channels):
    for channel in channels:
        prior.unregister(channel)
        check(channel.recv(16) == b"", "channel not released")
        channel.close()


def controlled_pool(folder):
    # Use the same PING, MSG_PEEK, full hold, drain and idle protocol as M50.
    source = runpy.run_path(str(Path(__file__).with_name("m50-run.py")))
    base = source["base"]
    with ExitStack() as stack:
        cid, peer = base["container"](stack, "redis:8.0", 6379, command=(
            "redis-server", "--save", "", "--appendonly", "yes", "--appendfsync", "everysec"))
        peer = int(peer)
        base["wait_ready"](peer, lambda: base["redis"](cid, "PING") == "PONG")
        info = base["redis"](cid, "INFO", "server")
        version = dict(line.split(":", 1) for line in info.splitlines() if ":" in line)["redis_version"]
        clients = [stack.enter_context(socket.create_connection((prior.HOST, peer), timeout=3))
                   for _ in range(POOL_SIZE)]
        meta = dict(pid=os.getpid(), peer=peer, ports=[c.getsockname()[1] for c in clients],
                    redis=version, image=base["docker"]("inspect", "-f", "{{.Image}}", cid))
        with obs.watch(folder) as observer:
            pid = observer.proc.pid
            meta["initial"] = prior.fd_count(pid)
            channels = register(stack, observer, clients)
            meta["active"] = prior.fd_count(pid)
            first = next(obs.previous.rows(folder/"observer.csv", obs.COLUMNS))
            anchor = meta["anchor"] = int(first[2])+200*MS
            events = []
            for i, (hold, phase) in enumerate(CASES):
                owner = i % POOL_SIZE
                row = source["event"](clients[owner], anchor+(500*i+phase)*MS, i, hold, phase)
                events.append(dict(id=f"m53-{i}", gen=owner+1, port=meta["ports"][owner], event=row))
            release(channels)
            meta["final"] = prior.fd_count(pid)
        return dict(kind="pool", meta=meta, events=events)


def classify(trace, start, end, gen, expected):
    samples = obs.inside(trace, start, end, "detail", gen)
    if not samples:
        return "no_frame"
    return "hit" if all(rx == expected for _, _, _, rx in samples) else "wrong"


def require_pool(counts):
    failed = {key: dict(expected=size, observed=dict(counts[key])) for key, size in REQUIRED.items()
              if counts[key]["hit"] != size or sum(counts[key].values()) != size}
    check(not failed, "incomplete controlled pool evidence "+json.dumps(failed, sort_keys=True))


def replay_pool(folder, data):
    trace, lives, stats = obs.read(folder)
    meta = data["meta"]
    check(re.fullmatch(r"8\.0\.\d+", meta["redis"]) and re.fullmatch("sha256:[0-9a-f]{64}", meta["image"]),
          "server identity")
    check(meta["active"] == meta["initial"]+2*POOL_SIZE and meta["initial"] == meta["final"] > 0, "FD leak")
    check(set(lives) == {("detail", i) for i in range(1, POOL_SIZE+1)}
          and len(meta["ports"]) == len(set(meta["ports"])) == POOL_SIZE, "wrong pool")
    anchor = meta["anchor"]
    origin = next(obs.clocks(folder))["offset_ns"]
    check(trace[0][0]-origin+200*MS == anchor, "wrong anchor")
    for gen, port in enumerate(meta["ports"], 1):
        life = lives["detail", gen]
        check((life["peer"], life["port"], life["pid"]) == (meta["peer"], port, meta["pid"]),
              "foreign socket")
    counts = {key: Counter(hit=0, wrong=0, no_frame=0, clock=0, phase=0)
              for key in REQUIRED}
    last = anchor
    for i, ((hold, phase), item) in enumerate(zip(CASES, data["events"], strict=True)):
        gen, row = item["gen"], item["event"]
        check(type(gen) is int and gen == i % POOL_SIZE+1 and item["id"] == f"m53-{i}"
              and item["port"] == meta["ports"][gen-1],
              "wrong ownership")
        quality, _ = m50_study.windows(row, i, hold, phase, anchor, last,
                                      anchor+(i+1)*500*MS, None, item["port"], origin)
        last = row["end"]
        if stats["max_clock_ns"] > MS:
            quality = "clock"
        for target in range(1, POOL_SIZE+1):
            life = lives["detail", target]
            check(life["open_mono_ns"] <= row["sent"] < row["end"] <= life["close_mono_ns"],
                  "connection lifetime")
            # Non-target connections must remain empty while the owner holds 7 bytes.
            label, expected = ("unread", 7) if target == gen else ("other", 0)
            start = row["start_wall"]
            stop = min(row["stop_wall"], start+hold*MS)
            counts[label][quality if quality != "unobserved" else classify(trace, start, stop, target, expected)] += 1
        begin = row["idle_wall"]
        end = min(row["end_wall"], begin+20*MS)
        counts["empty"][quality if quality != "unobserved" else classify(trace, begin, end, gen, 0)] += 1
    return dict(stats=stats, counts=counts)


def benchmark(folder):
    """Marginal costs in an idle, fixed-size pool. Measure copies after collection."""
    runs = []
    with ExitStack() as stack:
        listener = stack.enter_context(socket.create_server((prior.HOST, 0)))
        clients = []
        for _ in range(SOCKETS):
            clients.append(stack.enter_context(socket.create_connection(listener.getsockname(), timeout=3)))
            stack.enter_context(listener.accept()[0])
        for i, mode in enumerate("".join(ORDER)):
            with tempfile.TemporaryDirectory(dir="/dev/shm") as tmp:
                with obs._watch(tmp, mode) as observer:
                    first = prior.fd_count(observer.proc.pid)
                    start = time.monotonic_ns()
                    channels = register(stack, observer, clients) if mode != "A" else []
                    opened = time.monotonic_ns()
                    time.sleep(SLOTS*obs.PERIOD/1e9)
                    stop = time.monotonic_ns()
                    release(channels)
                    closed = time.monotonic_ns()
                    check(prior.fd_count(observer.proc.pid) == first, "benchmark FD leak")
                copy = 0
                if mode == "W":
                    before = time.monotonic_ns()
                    shutil.copytree(tmp, folder/f"w{i}")
                    copy = time.monotonic_ns()-before
                runs.append(dict(mode=mode, frames=observer.frames, polls=observer.polls, cpu_ns=observer.cpu_ns,
                                 start=start, opened=opened, stop=stop, closed=closed, copy_ns=copy))
    return dict(kind="bench", runs=runs)


def replay_benchmark(folder, data):
    runs = data["runs"]
    last = 0
    for i, (mode, row) in enumerate(zip("".join(ORDER), runs, strict=True)):
        check(row["mode"] == mode and all(type(v) is int for k, v in row.items() if k != "mode"),
              "invalid benchmark")
        check(last < row["start"] <= row["opened"] <= row["stop"] <= row["closed"]
              and row["stop"]-row["opened"] >= SLOTS*obs.PERIOD, "invalid timing")
        last = row["closed"]
        check(row["frames"] > 2 and row["cpu_ns"] > 0 and
              (0 < row["polls"] <= SOCKETS*row["frames"] if mode in "PW" else row["polls"] == 0),
              "benchmark counters")
        if mode == "W":
            trace, lives, _ = obs.read(folder/f"w{i}")
            check(len(trace) == row["frames"] and len(lives) == SOCKETS and
                  sum(len(clients) for _, _, clients in trace) == row["polls"] and row["copy_ns"] > 0,
                  "wrong output counts")
        else:
            check(row["copy_ns"] == 0, "unexpected output")
    # Retain signs and paired order. These do not estimate application latency.
    pairs = []
    for i in range(0, len(runs), 4):
        cpu = {r["mode"]: r["cpu_ns"] for r in runs[i:i+4]}
        pairs.append({b+"-"+a: cpu[b]-cpu[a] for a, b in ("AH", "HP", "PW")})
    return dict(sockets=SOCKETS, slots=SLOTS, delta_cpu_ns=pairs,
                cpu_ns={m: quantiles([row["cpu_ns"] for row in runs if row["mode"] == m]) for m in "AHPW"},
                copy_ns=quantiles([row["copy_ns"] for row in runs if row["mode"] == "W"]))


def controls(folder, collect=None):
    if collect:
        folder.mkdir()
        data = collect(folder)
        (folder/"run.json").write_text(json.dumps(data, sort_keys=True, indent=2)+"\n")
    files = list(folder.rglob("*"))
    check(all(not p.is_symlink() and (p.is_dir() or p.is_file() and p.stat().st_size < 4 << 20)
              for p in files), "unexpected file type or size")
    paths = sorted(p for p in files if p.is_file() and p != folder/"summary.json")
    data = json.loads((folder/"run.json").read_text())
    roots = [folder] if data["kind"] == "pool" else [
        folder/f"w{i}" for i, mode in enumerate("".join(ORDER)) if mode == "W"]
    expected = {root/name for root in roots for name in ("lifecycle.csv", "observer.csv")}
    check(set(paths) == expected | {folder/"run.json"}, "unexpected observer evidence")
    report = {"pool": replay_pool, "bench": replay_benchmark}[data["kind"]](folder, data)
    report["sha256"] = {str(p.relative_to(folder)): sha256(p.read_bytes()).hexdigest() for p in paths}
    serialized = json.dumps(report, sort_keys=True, indent=2)+"\n"
    if collect:
        (folder/"summary.json").write_text(serialized)
    check((folder/"summary.json").read_text() == serialized, "replay mismatch")
    print(data["kind"], report.get("counts", report.get("delta_cpu_ns")))
    # Even a failed control has a complete, independently replayable record.
    if data["kind"] == "pool":
        require_pool(report["counts"])


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description=__doc__)
    options = parser.add_mutually_exclusive_group()
    options.add_argument("--live", action="store_true")
    options.add_argument("--bench", type=Path)
    options.add_argument("--pool", type=Path)
    options.add_argument("--replay", type=Path)
    args = parser.parse_args()
    if args.bench or args.pool:
        controls(args.bench or args.pool, benchmark if args.bench else controlled_pool)
    elif args.replay:
        controls(args.replay)
    else:
        unittest.main(argv=["observer"], defaultTest=["Replay", "Loopback"] if args.live else ["Replay"])
