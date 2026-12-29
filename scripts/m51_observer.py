"""M51 Linux loopback FD observer and offline replay. No application socket I/O."""
from bisect import bisect_left
from collections import defaultdict
from contextlib import contextmanager
import csv
import fcntl
import os
from pathlib import Path
import select
import socket
import struct
import subprocess
import sys
import tempfile
import termios
import time

PERIOD = 4_000_000
COLUMNS = ("seq", "wall_ns", "mono_ns", "span_ns", "mono_span_ns", "late_ns", "cpu_ns", "active", "changes")
LIFECYCLE = ("arm", "pid", "gen", "port", "peer", "open_ns", "open_mono_ns", "close_ns", "close_mono_ns",
             "first_seq", "end_seq")
ARMS = {"D": "detail", "S": "stock"}


def check(ok, reason):
    if not ok:
        raise ValueError("M51 observer: "+reason)


def number(s):
    check(0 < len(s) <= 19 and s.isascii() and s.isdigit(), "expected unsigned integer")
    return int(s)


class Registry:
    def __init__(self):
        self.owners = {}
        self.generations = defaultdict(set)

    def register(self, arm, pid, gen, port, peer):
        check(arm in ARMS.values() and pid > 0 and gen > 0 and 0 < port < 65536 and 0 < peer < 65536,
              "invalid identity")
        check(self.owners.setdefault(arm, pid) == pid and len(set(self.owners.values())) == len(self.owners),
              "arm or PID changed")
        check(gen not in self.generations[arm], "duplicate generation")
        self.generations[arm].add(gen)

    def finish(self):
        for ids in self.generations.values():
            check(len(ids) == max(ids), "missing generation")


def accept_fd(channel, data, fd):
    fields = data.decode("ascii").split(" ")
    check(len(fields) == 6 and fields[0] == "open", "invalid registration")
    arm = fields[1]
    pid, gen, port, peer = map(number, fields[2:])
    creds = channel.getsockopt(socket.SOL_SOCKET, socket.SO_PEERCRED, 12)
    actual, uid, _ = struct.unpack("iII", creds)
    check((pid, os.geteuid()) == (actual, uid), "Unix peer mismatch")
    # The caller owns fd. Do not use settimeout or setblocking on a duplicate:
    # the underlying open-file description is shared with the application.
    client = socket.socket(fileno=fd)
    try:
        check(client.family == socket.AF_INET and client.type == socket.SOCK_STREAM and
              client.getsockopt(socket.SOL_SOCKET, socket.SO_PROTOCOL) == socket.IPPROTO_TCP and
              client.getsockname() == ("127.0.0.1", port) and client.getpeername() == ("127.0.0.1", peer),
              "TCP endpoint mismatch")
    finally:
        client.detach()
    return arm, pid, gen, port, peer


def counters(fd):
    tx = struct.unpack("=i", fcntl.ioctl(fd, termios.TIOCOUTQ, bytes(4)))[0]
    rx = struct.unpack("=i", fcntl.ioctl(fd, termios.FIONREAD, bytes(4)))[0]
    check(tx >= 0 and rx >= 0, "negative queue size")
    return tx, rx


def collect(listener, output, lifecycle):
    """Single-threaded control commits cannot interleave with any scan."""
    writer = csv.writer(output, lineterminator="\n")
    writer.writerow(COLUMNS)
    log = csv.writer(lifecycle, lineterminator="\n")
    log.writerow(LIFECYCLE)
    registry = Registry()
    pending, active, previous = {}, {}, {}
    seq = 0

    def scan(due=None, marker=""):
        nonlocal seq
        changes = []
        mono = time.monotonic_ns()
        wall = time.time_ns()
        for channel, item in active.items():
            value = counters(item[0])
            if value != previous.get(channel, (0, 0)):
                arm, _, gen, _, _ = item[1]
                changes.append(f"{arm[0].upper()}{gen}:{value[0]}:{value[1]}")
                previous[channel] = value
        span = time.time_ns()-wall
        duration = time.monotonic_ns()-mono
        writer.writerow((seq, wall, mono, span, duration, mono-due if due else 0,
                         time.process_time_ns(), len(active), marker or "|".join(changes)))
        seq += 1
        return mono

    def message(channel):
        data, fds, flags, _ = socket.recv_fds(channel, 128, 2, socket.MSG_CMSG_CLOEXEC)
        try:
            check(data and not flags & (socket.MSG_TRUNC | socket.MSG_CTRUNC), "EOF or truncated control packet")
            if channel in pending:
                check(len(fds) == 1, "expected one descriptor")
                spec = accept_fd(channel, data, fds[0])
                registry.register(*spec)
                check(all(item[1][3] != spec[3] for item in active.values()), "active port reused")
                active[channel] = fds.pop(), spec, time.time_ns(), time.monotonic_ns(), seq
                del pending[channel]
                channel.sendall(b"ok")
            else:
                check(not fds and data == b"close", "invalid close")
                fd, spec, opened, mono, first = active.pop(channel)
                previous.pop(channel, None)
                try:
                    os.close(fd)
                    log.writerow((*spec, opened, mono, time.time_ns(), time.monotonic_ns(), first, seq))
                    channel.sendall(b"ok")
                finally:
                    channel.close()
        finally:
            for fd in fds:
                os.close(fd)

    try:
        due = scan(marker="begin")+PERIOD
        print("ready", flush=True)
        while True:
            readers = [sys.stdin, listener, *pending, *active]
            ready, _, _ = select.select(readers, [], [], max(0, (due-time.monotonic_ns())/1e9))
            if sys.stdin in ready:
                check(not active and not pending and listener not in ready, "unreleased registrations")
                registry.finish()
                scan(marker="end")
                return
            for channel in ready:
                if channel is listener:
                    conn, _ = listener.accept()
                    conn.setblocking(False)
                    pending[conn] = time.monotonic_ns()
                else:
                    message(channel)
            now = time.monotonic_ns()
            check(all(now-start < 5_000_000_000 for start in pending.values()), "registration timeout")
            if now >= due:
                scan(due)
                due += (1+(time.monotonic_ns()-due)//PERIOD)*PERIOD
    finally:
        for channel in pending:
            channel.close()
        for channel, item in active.items():
            os.close(item[0])
            channel.close()


class Observer:
    def __init__(self, path, proc):
        self.path, self.proc = path, proc

    def check(self):
        if os.path.lexists(self.path+".error"):
            raise RuntimeError("M51 application handoff failed")
        if self.proc.poll() is not None:
            reason = "" if self.proc.stdout.closed else self.proc.stdout.readline(256).decode(errors="replace").strip()
            raise RuntimeError("M51 observer exited: "+(reason or str(self.proc.returncode)))


@contextmanager
def watch(folder):
    root = Path(folder).resolve(strict=True)
    frames, life = root/"observer.csv", root/"lifecycle.csv"
    for f in (frames, life):
        if os.path.lexists(f):
            raise FileExistsError(f)
    tmp = tempfile.gettempdir()
    if len(os.fsencode(tmp)) > 70:
        tmp = "/tmp"
    with tempfile.TemporaryDirectory(prefix="m51-", dir=tmp) as private, frames.open("x") as out, life.open("x") as log:
        path = str(Path(private).absolute()/"control")
        fds = out.fileno(), log.fileno()
        cmd = [sys.executable, "-B", __file__, path, *map(str, fds)]
        with subprocess.Popen(cmd, pass_fds=fds, stdin=subprocess.PIPE, stdout=subprocess.PIPE) as proc:
            observer = Observer(path, proc)
            try:
                if not select.select([proc.stdout], [], [], 10)[0] or proc.stdout.readline(256) != b"ready\n":
                    raise RuntimeError("M51 observer startup failed")
                yield observer
                observer.check()
            finally:
                proc.stdin.close()
                try:
                    proc.wait(timeout=5)
                except subprocess.TimeoutExpired:
                    proc.kill()
                    proc.wait()
                    raise
            if proc.returncode or os.path.lexists(path+".error"):
                observer.check()


def rows(path, header):
    check(path.is_file() and not path.is_symlink(), "missing file or symlink")
    with path.open(newline="") as stream:
        reader = csv.reader(stream, strict=True)
        check(next(reader, None) == list(header), "invalid columns")
        for row in reader:
            check(len(row) == len(header), "length mismatch")
            yield row


def read(folder):
    """Return wall-clock frames, lifetimes keyed by (arm, gen), and sampler statistics."""
    root = Path(folder)
    lives, starts, ends = {}, defaultdict(list), defaultdict(list)
    registry = Registry()
    for row in rows(root/"lifecycle.csv", LIFECYCLE):
        arm = row[0]
        pid, gen, port, peer, opened, mono, closed, stop, first, end = fields = tuple(map(number, row[1:]))
        registry.register(arm, pid, gen, port, peer)
        check(0 < opened <= closed and 0 < mono <= stop and 0 < first <= end, "invalid lifetime")
        key = arm, gen
        lives[key] = dict(zip(LIFECYCLE, (arm, *fields), strict=True))
        if first < end:
            starts[first].append(key)
            ends[end].append(key)
    registry.finish()
    latest = {}
    for life in sorted(lives.values(), key=lambda r: r["open_mono_ns"]):
        prev = latest.get(life["port"])
        check(not prev or (prev["close_mono_ns"] <= life["open_mono_ns"] and prev["close_ns"] <= life["open_ns"]),
              "overlapping client ports")
        latest[life["port"]] = life

    trace, bounds = [], []
    current = {}
    n, cpu, gap, span, late, peak, missed, slot = (0,)*8
    ended = False
    for row in rows(root/"observer.csv", COLUMNS):
        index, wall, mono, length, elapsed, delay, used, active = map(number, row[:-1])
        changes = row[-1]
        check(index == n and not ended and used >= cpu and min(wall, mono, length, elapsed) > 0, "scan numbers")
        if not n:
            check(changes == "begin" and active == delay == 0, "missing first frame")
            anchor, initial = mono, used
            low = high = wall-mono
        else:
            check(wall >= trace[-1][1] and mono >= bounds[-1][1], "overlapping frames")
            gap = max(gap, wall-trace[-1][1])
            if changes == "end":
                check(active == delay == 0, "invalid final frame")
                missed += max(0, (mono-anchor-1)//PERIOD-slot)
                ended = True
            else:
                tick, rem = divmod(mono-delay-anchor, PERIOD)
                check(rem == 0 and tick > slot and mono-delay >= bounds[-1][1], "off grid")
                missed += tick-slot-1
                slot = tick
        # Copy only on change. A newly registered socket has empty queues until
        # this frame records its actual nonzero value, even on a reused port.
        if n in starts or n in ends or changes:
            current = current.copy()
        for key in ends.get(n, ()):
            del current[key]
        for key in starts.get(n, ()):
            current[key] = (0, 0)
        check(active == len(current), "active count")
        if n and not ended and changes:
            seen = set()
            for change in changes.split("|"):
                check(change and change[0] in ARMS, "invalid arm")
                gen, tx, rx = map(number, change[1:].split(":"))
                key = ARMS[change[0]], gen
                check(key in current and key not in seen and max(tx, rx) < 2**31 and current[key] != (tx, rx),
                      "bad queue delta")
                seen.add(key)
                current[key] = tx, rx
        trace.append((wall, wall+length, current))
        bounds.append((mono, mono+elapsed))
        low = min(low, wall-mono, wall+length-mono-elapsed)
        high = max(high, wall-mono, wall+length-mono-elapsed)
        span, late, peak = max(span, length), max(late, delay), max(peak, active)
        n, cpu = n+1, used
    check(ended and not current and cpu > initial, "incomplete trace")
    for life in lives.values():
        for label, field in (("open", "first_seq"), ("close", "end_seq")):
            i = life[field]
            check(i < n and trace[i-1][1] <= life[label+"_ns"] <= trace[i][0] and
                  bounds[i-1][1] <= life[label+"_mono_ns"] <= bounds[i][0], "lifetime splits a scan")
    return trace, lives, dict(n=n, cpu_ns=cpu-initial, max_gap_ns=gap, max_span_ns=span,
                              max_late_ns=late, peak_active=peak, missed=missed, max_clock_ns=high-low)


def inside(trace, start_ns, end_ns, arm, gen):
    """Only complete scans fully inside this call and observing its exact generation."""
    key = arm, gen
    left, right = bisect_left(trace, (start_ns,)), bisect_left(trace, (end_ns,))
    return [(start, end, *clients[key]) for start, end, clients in trace[left:right]
            if end <= end_ns and key in clients]


if __name__ == "__main__":
    try:
        with socket.socket(socket.AF_UNIX, socket.SOCK_SEQPACKET) as listener, \
                os.fdopen(int(sys.argv[2]), "w", newline="") as out, \
                os.fdopen(int(sys.argv[3]), "w", newline="") as life:
            listener.bind(sys.argv[1])
            listener.listen()
            collect(listener, out, life)
    except (ValueError, OSError) as exc:
        print(str(exc), flush=True)
        sys.exit(1)
