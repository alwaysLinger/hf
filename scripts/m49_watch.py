"""Independent M49 observer of the isolated Redis IPv4 loopback publication.

The experiment kernel has no TCP socket diagnostics. Use M48's /proc/net/tcp
filter and evidence format explicitly. The revised schedule scans at 18 to
118 ms in 10 ms steps and at 148, 198, 298 and 398 ms of each 500 ms batch.
Pass initial=True to reproduce the original 27-point calibration schedule.
Both schedules use the absolute grid and skip missed slots without catch-up.
"""
from bisect import bisect_left, bisect_right
from contextlib import contextmanager
import csv
import os
from pathlib import Path
import runpy
import select
import subprocess
import sys
import time

legacy = runpy.run_path(str(Path(__file__).with_name("m48_watch.py")))
COLUMNS, PERIOD = legacy["COLUMNS"], legacy["PERIOD"]
overlap, fields, local = legacy["overlap"], legacy["fields"], legacy["local"]
BATCH = 500_000_000
BUSY = 160_000_000
IDLE_PERIOD = 50_000_000
INITIAL_OFFSETS = (*range(0, BUSY, PERIOD), *range(BUSY, BATCH, IDLE_PERIOD))
OFFSETS = tuple(ms*1_000_000 for ms in (*range(18, 119, 10), 148, 198, 298, 398))


def check(ok, message):
    if not ok:
        raise ValueError("M49 observer: "+message)


def next_scan(anchor, now, *, initial=False):
    """Return the first grid point strictly after now. Never catch up in a burst."""
    offsets = INITIAL_OFFSETS if initial else OFFSETS
    if now < anchor:
        return anchor + offsets[0]
    batch, offset = divmod(now - anchor, BATCH)
    index = bisect_right(offsets, offset)
    if index == len(offsets):
        return anchor + (batch+1)*BATCH + offsets[0]
    return anchor + batch*BATCH + offsets[index]


def collect(stream, port, *, initial=False):
    writer = csv.writer(stream, lineterminator="\n")
    writer.writerow(COLUMNS)
    table = Path("/proc/net/tcp")
    previous = {}
    seq = 0

    def scan(late):
        nonlocal previous, seq
        start = time.time_ns()
        current = local(table, port)
        span = time.time_ns()-start
        if current is None:
            # Duplicate source port in a non-atomic walk. Leave the last valid
            # inventory intact for the next delta, never for this frame.
            writer.writerow((seq, start, span, late, time.process_time_ns(), 0, 0, 0, 0, 0, 0, 1))
        else:
            changed = sorted(p for p in previous.keys() | current.keys() if previous.get(p) != current.get(p))
            writer.writerow((seq, start, span, late, time.process_time_ns(), len(current), len(changed), 0, 0, 0, 0, 0))
            for p in changed:
                writer.writerow((seq, 0, 0, 0, 0, 0, 0, p, int(p in current), *current.get(p, (0, 0)), 0))
            previous = current
        seq += 1

    # Forced scans bracket both wall-clock anchors. The scheduling handshake
    # waits only for the grid to be set, never for a TCP table walk.
    scan(0)
    print("ready", flush=True)
    line = sys.stdin.buffer.readline(32)
    if not line:
        return
    anchor = int(line)
    deadline = next_scan(anchor, anchor-1, initial=initial)
    print("aligned", flush=True)
    while True:
        if select.select([sys.stdin], [], [], max(0, (deadline-time.monotonic_ns())/1e9))[0]:
            scan(0)
            return
        scan(max(0, time.monotonic_ns()-deadline))
        deadline = next_scan(anchor, time.monotonic_ns(), initial=initial)


class Observer:
    def __init__(self, proc):
        self.proc = proc
        self.aligned = False

    def expect(self, token):
        check(select.select([self.proc.stdout], [], [], 15)[0] and
              self.proc.stdout.readline(32) == token, "sampler handshake")

    def align(self, start_ns):
        check(not self.aligned and type(start_ns) is int and 0 < start_ns < 2**63, "invalid start")
        self.proc.stdin.write(f"{start_ns}\n".encode())
        self.proc.stdin.flush()
        self.expect(b"aligned\n")
        self.aligned = True


@contextmanager
def watch(path, port, *, initial=False):
    check(type(port) is int and 0 < port <= 65535, "invalid test port")
    check(type(initial) is bool, "invalid schedule")
    with Path(path).open("x") as stream:
        fd = stream.fileno()
        cmd = [sys.executable, "-B", __file__, str(fd), str(port)]
        if initial:
            cmd.append("--initial")
        with subprocess.Popen(cmd, pass_fds=(fd,), stdin=subprocess.PIPE, stdout=subprocess.PIPE) as proc:
            observer = Observer(proc)
            try:
                observer.expect(b"ready\n")
                yield observer
                check(observer.aligned, "missing window alignment")
            finally:
                proc.stdin.close()
                try:
                    proc.wait(timeout=10)
                except subprocess.TimeoutExpired:
                    proc.kill()
                    raise
            check(proc.returncode == 0, "sampler failed")


class Ambiguous(dict):
    """Empty for M48 lookups, distinct from a complete empty scan."""


def read(path, start_wall_ns, end_wall_ns):
    trace, stats = legacy["read"](path, start_wall_ns, end_wall_ns)
    if stats["ambiguous"]:
        marked = 0
        with Path(path).open(newline="") as stream:
            rows = csv.reader(stream, strict=True)
            next(rows)
            for row in rows:
                if int(row[-1]):
                    index, stamp = map(int, row[:2])
                    a, b, late, clients = trace[index]
                    check(a == stamp and not clients, "ambiguous frame changed during replay")
                    trace[index] = (a, b, late, Ambiguous())
                    marked += 1
        check(marked == stats["ambiguous"], "ambiguous count changed during replay")
    return trace, stats


def coverage(trace, start_ns, end_ns, client_port):
    """Count fully enclosed frames by evidence quality. No frame gives three zeros."""
    check(start_ns < end_ns and 0 < client_port <= 65535, "lookup")
    valid = ambiguous = missing = 0
    left = bisect_left(trace, (start_ns,))
    right = bisect_left(trace, (end_ns,))
    for _, end, _, clients in trace[left:right]:
        if end <= end_ns:
            if isinstance(clients, Ambiguous):
                ambiguous += 1
            elif client_port in clients:
                valid += 1
            else:
                missing += 1
    return dict(valid=valid, ambiguous=ambiguous, missing=missing)


if __name__ == "__main__":
    check(sys.argv[3:] in ([], ["--initial"]), "invalid schedule")
    with os.fdopen(int(sys.argv[1]), "w", newline="") as output:
        collect(output, int(sys.argv[2]), initial=bool(sys.argv[3:]))
