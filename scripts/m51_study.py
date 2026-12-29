"""M51 frozen collection inputs and treatment gates."""
import csv
from hashlib import sha256
import json
from pathlib import Path
import re

from m50_study import quantiles

ROOT = Path(__file__).resolve().parents[1]
PLAN = ROOT/"plans/m51"
BASE = "2a705c3302e79f3d305be54c7dea1d2d983e3dbe"
PROTOCOL = "feedb7f3dcd781482657c612c8287ad83f52625fd19c70379fd4d4f518d8c1a7"
STABLE = ("go1.26.12", "go1.27.0")
LOADS = ("quiet", "sync")
SYNC = ["seq", "scheduled_ns", "start_ns", "end_ns", "result"]
MS = 1_000_000


def check(ok, reason):
    if not ok:
        raise ValueError("M51: "+reason)


def sources():
    paths = [ROOT/"scripts"/name for name in (
        "m51-run.py", "m51_study.py", "m51_observer.py", "m50_load.py", "m50_study.py",
        "m49-run.py", "m49_watch.py", "m48_watch.py", "m47-run.py", "m46-run.py", "m46_queues.py", "m45-run.py", "m45_redis.py",
        "m45-pulse.py", "m44-run.py", "m44-schedule.py", "m43-run.py", "m42-run.py", "m41-run.py", "m41_persistence.py",
        "m39-run.py", "m44-build.sh", "m42-build.sh")]
    paths.extend([PLAN/"fixture.json", PLAN/"protocol.md", ROOT/"plans/m50/next.md",
                  ROOT/"plans/m49/protocol.md", ROOT/"plans/m49/recheck.md"])
    paths.append(ROOT/"src/queue/reliable/transition.lua")
    paths.extend(ROOT/"src/fixtures/m51"/name for name in ("handoff.go.tmpl", "handoff.patch"))
    hashes = {str(p.relative_to(ROOT)): sha256(p.read_bytes()).hexdigest() for p in paths}
    check(hashes["plans/m51/protocol.md"] == PROTOCOL, "changed protocol")
    return hashes


def deployment(paths, smoke):
    a, b = [json.loads(p.read_bytes()) for p in paths]
    expected = json.loads((PLAN/"fixture.json").read_bytes())
    check(a == b == dict(expected, go=a["go"], app_sha256=a["app_sha256"]) and
          a["candidate"] == BASE and a["module"] == "github.com/hyperf/hf" and
          re.fullmatch("[a-f0-9]{64}", a["app_sha256"]) and
          a["go"] in (STABLE+("go1.28rc1",) if smoke else STABLE), "deployment")
    return a


def order(smoke):
    for n in range(1 if smoke else 3):
        for load in LOADS[::-1] if n == 1 else LOADS:
            for i in range(n*3, n*3+3):
                yield load, f"k{i}"


def reasons(*, exceeded, lost, slots, bounded, target, errors, dropped):
    return [key for key, hit in (
        ("p99", exceeded), ("sync", 100*lost > slots), ("resources", not bounded),
        ("no_slow_calls", target is None), ("coverage", target is False),
        ("errors", errors), ("dropped", dropped)) if hit]


def sync_stats(windows, rows):
    slots = previous = 0
    durations = []
    for w in windows:
        n = w["duration_ms"]//50
        count = w["sync_count"]
        check(type(count) is int and 0 < count <= n, "sync count")
        slots += n
        last = -1
        for _ in range(count):
            row = next(rows, None)
            check(row is not None and len(row) == len(SYNC), "missing sync")
            seq, due, start, end, size = map(int, row)
            check(last < seq < n and due == w["start_ns"] + seq*50*MS and
                  previous <= due <= start < end and start < due+50*MS and size == 4096,
                  "sync grid, order or write")
            previous, last = end, seq
            durations.append(end-start)
    check(next(rows, None) is None, "extra sync")
    return dict(slots=slots, lost=slots-len(durations), latency_ns=quantiles(durations))


def sync_file(path, windows):
    with path.open(newline="") as stream:
        rows = csv.reader(stream)
        check(next(rows, None) == SYNC, "sync header")
        return sync_stats(windows, rows)
