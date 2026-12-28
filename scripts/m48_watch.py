"""Independent process observing the isolated IPv4 Redis loopback publication.

Read one /proc/net/tcp snapshot every 8 ms. Only established client-side
connections to the chosen localhost port are retained. A frame records the
actual scan interval, the sampler's scheduling delay, CPU time and the number
of client ports. Delta rows describe *all* changes since the previous scan.
A newly absent port disappears from the snapshot; missing never means zero.
"""
from bisect import bisect_left
from contextlib import contextmanager
import csv
import os
from pathlib import Path
import select
import subprocess
import sys
import time

PERIOD = 8_000_000
COLUMNS = ("seq", "start_ns", "span_ns", "late_ns", "cpu_ns", "clients", "changes",
           "port", "present", "tx", "rx", "ambiguous")


def check(ok, message):
    if not ok:
        raise ValueError("M48 observer: "+message)


def local(path, port):
    target = f" 0100007F:{port:04X} 01 ".encode()
    result = {}
    with path.open("rb") as stream:
        check(b"tx_queue rx_queue" in stream.readline(), "missing TCP table")
        for line in stream:
            if target not in line:
                continue
            fields = line.split(None, 5)
            if not fields[1].startswith(b"0100007F:"):
                continue
            origin = int(fields[1].split(b":")[1], 16)
            tx, rx = fields[4].split(b":")
            # /proc is a sequential walk, not an atomic snapshot. A socket
            # can appear twice while the table changes. Discard this scan.
            if origin in result:
                return None
            result[origin] = (int(tx, 16), int(rx, 16))
    return result


def collect(stream, port):
    writer = csv.writer(stream, lineterminator="\n")
    writer.writerow(COLUMNS)
    table = Path("/proc/net/tcp")
    previous = {}
    seq = 0
    deadline = time.monotonic_ns()
    while True:
        # Select also wakes up on EOF. The forced first and final scans
        # bracket the parent's anchors and have no scheduled wakeup time.
        stop = seq and select.select([sys.stdin], [], [], max(0, (deadline-time.monotonic_ns())/1e9))[0]
        scheduled = time.monotonic_ns()
        late = max(0, scheduled-deadline) if seq and not stop else 0
        start = time.time_ns()
        current = local(table, port)
        span = time.time_ns()-start
        if current is None:
            # The next valid delta is relative to the last valid frame.
            writer.writerow((seq, start, span, late, time.process_time_ns(), 0, 0, 0, 0, 0, 0, 1))
        else:
            changed = sorted(p for p in previous.keys() | current.keys() if previous.get(p) != current.get(p))
            writer.writerow((seq, start, span, late, time.process_time_ns(), len(current), len(changed), 0, 0, 0, 0, 0))
            for p in changed:
                writer.writerow((seq, 0, 0, 0, 0, 0, 0, p, int(p in current), *current.get(p, (0, 0)), 0))
            previous = current
        if not seq:
            print("ready", flush=True)
        if stop:
            break
        seq += 1
        # Keep the absolute grid, skipping missed slots instead of catching up.
        deadline += (1 + max(0, time.monotonic_ns()-deadline)//PERIOD)*PERIOD


@contextmanager
def watch(path, port):
    """Start before the window's opening anchor and stop after its closing one."""
    check(type(port) is int and 0 < port <= 65535, "invalid test port")
    with Path(path).open("x") as stream:
        fd = stream.fileno()
        cmd = [sys.executable, "-B", __file__, str(fd), str(port)]
        with subprocess.Popen(cmd, pass_fds=(fd,), stdin=subprocess.PIPE, stdout=subprocess.PIPE) as proc:
            try:
                check(select.select([proc.stdout], [], [], 15)[0] and
                      proc.stdout.readline(32) == b"ready\n", "startup failed")
                yield
            finally:
                proc.stdin.close()
                try:
                    proc.wait(timeout=10)
                except subprocess.TimeoutExpired:
                    proc.kill()
                    raise
            check(proc.returncode == 0, "sampler failed")


def fields(row):
    check(len(row) == len(COLUMNS) and all(v.isascii() and v.isdigit() and len(v) <= 19 for v in row),
          "unsigned fields expected")
    return tuple(map(int, row))


def read(path, start_wall_ns, end_wall_ns):
    """Replay a window. n counts all scans, inside only those wholly within
    the anchors. CPU, late, span and inter-scan gap summaries include bookends.
    """
    trace, clients = [], {}
    cpu = ambiguous = 0
    with Path(path).open(newline="") as stream:
        reader = csv.reader(stream, strict=True)
        check(next(reader, None) == list(COLUMNS), "columns")
        for seq, row in enumerate(reader):
            index, start, span, late, cumulative, count, changes, *padding, invalid = fields(row)
            check(index == seq and not any(padding) and start > 0 and span > 0 and
                  (not trace or trace[-1][1] <= start) and cumulative >= cpu, "order, interval or CPU")
            check((late <= start-trace[-1][0] if trace else late == 0) and
                  max(count, changes) <= 65535, "delay or inventory")
            check(invalid in (0, 1) and not (invalid and (count or changes)), "invalid scan flag")
            ambiguous += invalid
            if changes:
                clients = clients.copy()
            previous = 0
            for _ in range(changes):
                values = fields(next(reader, []))
                port, present, tx, rx = values[7:11]
                check(values[0] == seq and not values[11] and not any(values[1:7]) and previous < port <= 65535
                      and present in (0, 1) and max(tx, rx) < 2**32, "invalid change")
                if present:
                    check(clients.get(port) != (tx, rx), "redundant change")
                    clients[port] = (tx, rx)
                else:
                    check(port in clients and not (tx or rx), "invalid removal")
                    del clients[port]
                previous = port
            check(invalid or len(clients) == count, "connection inventory")
            trace.append((start, start+span, late, {} if invalid else clients))
            cpu = cumulative
            if not seq:
                initial = cpu
    check(len(trace) >= 3 and trace[0][1] <= start_wall_ns < end_wall_ns <= trace[-1][0]
          and trace[-1][2] == 0, "window coverage")
    inside = [r for r in trace if start_wall_ns <= r[0] and r[1] <= end_wall_ns]
    check(any(r[3] for r in inside), "no established client observed")
    spans = sorted(row[1]-row[0] for row in trace)
    delays = sorted(row[2] for row in trace)
    rank = -1-len(trace)//100
    return trace, dict(n=len(trace), inside=len(inside), ambiguous=ambiguous, cpu_ns=cpu-initial,
                       max_late_ns=delays[-1], p99_late_ns=delays[rank],
                       p99_span_ns=spans[rank], max_span_ns=spans[-1],
                       max_gap_ns=max(b[0]-a[1] for a, b in zip(trace, trace[1:])))


def overlap(trace, start_ns, end_ns, client_port):
    """Correlate a known client port in a call or a narrower sampling gap.

    n counts intersecting scans containing the port. Only fully enclosed scans
    contribute to inside and peak values. max_gap_ns excludes the scan spans,
    while max_blind_ns bounds the blind period conservatively, allowing for
    an unknown observation instant anywhere in each scan. Both include edges.
    """
    check(start_ns < end_ns and 0 < client_port <= 65535, "lookup")
    left = max(0, bisect_left(trace, (start_ns,))-1)
    right = bisect_left(trace, (end_ns,))
    rows = [(a, b, late, clients[client_port]) for a, b, late, clients in trace[left:right]
            if b > start_ns and client_port in clients]
    inside = [r for r in rows if start_ns <= r[0] and r[1] <= end_ns]
    edges = [(start_ns, start_ns), *(r[:2] for r in inside), (end_ns, end_ns)]
    return dict(n=len(rows), inside=len(inside),
                max_gap_ns=max(b[0]-a[1] for a, b in zip(edges, edges[1:])),
                max_blind_ns=max(b[1]-a[0] for a, b in zip(edges, edges[1:])),
                late_ns=max((r[2] for r in inside), default=None),
                tx=max((r[3][0] for r in inside), default=None),
                rx=max((r[3][1] for r in inside), default=None))


if __name__ == "__main__":
    with os.fdopen(int(sys.argv[1]), "w", newline="") as output:
        collect(output, int(sys.argv[2]))
