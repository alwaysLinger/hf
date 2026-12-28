"""Sample established TCP queues at both ends of an isolated Redis publication.

Each observation has a time interval. Filtering is by the entire test port,
including PING and MONITOR, never by a particular command or connection.
Only counts and byte sums cross the container boundary.
"""
from bisect import bisect_left
from concurrent.futures import ThreadPoolExecutor
from contextlib import contextmanager
import csv
from pathlib import Path
import re
import select
import subprocess
import threading
import time

PERIOD = 50_000_000
COLUMNS = ("seq", "start_ns", "app_begin_offset_ns", "app_end_offset_ns", "span_ns",
           "app_n", "app_tx", "app_rx", "redis_n", "redis_tx", "redis_rx")
QUEUES = ("app_tx", "app_rx", "redis_tx", "redis_rx")

# A single interactive mawk process per online window. Redis listens on
# 6379 (0x18EB). Linux exposes the unacknowledged and unread bytes in hex.
SCRIPT = r"""
function number(s,    i,n) {
    if (length(s) != 8 || s ~ /[^0-9A-F]/) exit 3
    for (i=1; i<=8; i++) n = n*16 + index("0123456789ABCDEF",substr(s,i,1))-1
    return n
}
function sample(file,   rc,line,v,q) {
    if ((getline line < file) != 1 || line !~ /tx_queue +rx_queue/) exit 3
    while ((rc = getline line < file) > 0) {
        split(line,v)
        if (v[2] ~ /:18EB$/ && v[4] == "01") {
            if (split(v[5],q,":") != 2) exit 3
            n++
            tx += number(q[1])
            rx += number(q[2])
        }
    }
    if (rc != 0) exit 3
    close(file)
}
BEGIN { print "ready"; fflush() }
{
    n=tx=rx=0
    sample("/proc/net/tcp")
    if (ipv6) sample("/proc/net/tcp6")
    printf "%s %.0f %.0f %.0f\n", $1,n,tx,rx
    fflush()
}
"""
LAUNCH = """
command -v mawk >/dev/null || { echo 'M46 requires mawk in the Redis image' >&2; exit 2; }
ipv6=0
if test -e /proc/net/tcp6; then ipv6=1; fi
exec mawk -W interactive -v ipv6="$ipv6" "$1"
"""


def check(ok, message):
    if not ok:
        raise ValueError("M46 queues: "+message)


def local(paths, port):
    # The published address is 127.0.0.1. Include IPv4-mapped IPv6 clients.
    target = f"0100007F:{port:04X}".encode()
    destinations = (target, b"0000000000000000FFFF0000"+target)
    n = tx = rx = 0
    for path in paths:
        with path.open("rb") as stream:
            check(b"tx_queue rx_queue" in stream.readline(), "missing TCP table")
            for line in stream:
                if target not in line:
                    continue
                fields = line.split(None, 5)
                if fields[2] in destinations and fields[3] == b"01":
                    left, right = fields[4].split(b":")
                    n += 1
                    tx += int(left, 16)
                    rx += int(right, 16)
    return n, tx, rx


def reply(proc):
    check(select.select([proc.stdout], [], [], 10)[0], "container sampler timeout")
    line = proc.stdout.readline(100)
    check(line.endswith(b"\n"), "container sampler exited or malformed reply")
    return line


@contextmanager
def watch(path, port, broker):
    """Wrap the entire online window, including its clock anchors."""
    check(0 < port < 65536 and re.fullmatch("[a-f0-9]{12,64}", broker), "test endpoint")
    cmd = ["docker", "exec", "-i", broker, "sh", "-ec", LAUNCH, "m46", SCRIPT]
    paths = [Path("/proc/net/tcp")]
    if Path("/proc/net/tcp6").exists():
        paths.append(Path("/proc/net/tcp6"))
    with Path(path).open("x", newline="") as stream, subprocess.Popen(
            cmd, stdin=subprocess.PIPE, stdout=subprocess.PIPE) as proc:
        writer = csv.writer(stream, lineterminator="\n")
        writer.writerow(COLUMNS)
        stopped = threading.Event()

        def sample(seq):
            start = time.time_ns()
            proc.stdin.write(f"{seq}\n".encode())
            proc.stdin.flush()
            begin = time.time_ns()
            app = local(paths, port)
            end = time.time_ns()
            response = reply(proc)
            finish = time.time_ns()
            index, n, tx, rx = map(int, response.split())
            check(index == seq, "out-of-order reply")
            writer.writerow((seq, start, begin-start, end-start, finish-start, *app, n, tx, rx))

        def repeat(deadline):
            seq = 1
            while not stopped.wait(max(0, (deadline-time.monotonic_ns())/1e9)):
                deadline = time.monotonic_ns()+PERIOD
                sample(seq)
                seq += 1
            sample(seq)

        try:
            check(reply(proc) == b"ready\n", "container sampler startup")
            first_deadline = time.monotonic_ns()+PERIOD
            sample(0)
            with ThreadPoolExecutor(max_workers=1) as pool:
                task = pool.submit(repeat, first_deadline)
                try:
                    yield
                finally:
                    stopped.set()
                task.result()
        finally:
            proc.stdin.close()
            try:
                proc.wait(timeout=5)
            except subprocess.TimeoutExpired:
                proc.kill()
                raise
        check(proc.returncode == 0, "container sampler failed")


def read(path, start_wall_ns, end_wall_ns):
    """Return nonoverlapping observation intervals and sampling quality."""
    rows = []
    with Path(path).open(newline="") as stream:
        reader = csv.reader(stream, strict=True)
        check(next(reader, None) == list(COLUMNS), "columns")
        for i, row in enumerate(reader):
            check(len(row) == len(COLUMNS), "field count")
            seq, start, a, b, span, *values = map(int, row)
            check(seq == i and start > 0 and 0 <= a < b <= span and
                  (not rows or rows[-1][1] <= start), "sample order or duration")
            for n, tx, rx in (values[:3], values[3:]):
                check(0 <= n <= 65535 and 0 <= min(tx, rx) and max(tx, rx) <= n*0xffffffff,
                      "socket count or bytes")
            rows.append((start, start+span, *values))
    check(len(rows) >= 3 and rows[0][1] <= start_wall_ns < end_wall_ns <= rows[-1][0],
          "window coverage")
    inside = [r for r in rows if start_wall_ns <= r[0] and r[1] <= end_wall_ns]
    check(any(r[2] for r in inside) and any(r[5] for r in inside), "empty side")
    spans = sorted(r[1]-r[0] for r in rows)
    return rows, dict(n=len(rows), inside=len(inside), p99_span_ns=spans[-1-len(spans)//100],
                      max_span_ns=spans[-1], max_gap_ns=max(y[0]-x[0] for x, y in zip(rows, rows[1:])),
                      peaks={name: max(r[j] for r in rows) for j, name in enumerate(COLUMNS[5:], 2)})


def overlap(samples, start_ns, end_ns):
    """Count intersecting and fully enclosed observations, preserving gaps."""
    check(start_ns < end_ns, "invalid lookup interval")
    left = max(0, bisect_left(samples, (start_ns,))-1)
    right = bisect_left(samples, (end_ns,))
    rows = [r for r in samples[left:right] if r[1] > start_ns]
    result = dict(n=len(rows), inside=sum(start_ns <= r[0] and r[1] <= end_ns for r in rows))
    for key, col in zip(QUEUES, (3, 4, 6, 7), strict=True):
        result[key] = max((r[col] for r in rows), default=None)
    return result
