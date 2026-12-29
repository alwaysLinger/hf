"""Bounded cross-clock reads for a Linux FD observer on the M51 wire and CSV formats."""
from contextlib import contextmanager
import csv
import os
from pathlib import Path
import select
import socket
import subprocess
import sys
import tempfile
import time

import m51_observer as previous
from m51_observer import COLUMNS, LIFECYCLE, PERIOD, check, inside

BRACKET_NS = 10_000


def stamp():
    """Take the first narrow bracket, or expose the last wide one after three tries.

    This only reads clocks, never retries a scan. A preemption before scanning
    increases lateness and a preemption after scanning extends the frame. The
    accepted outer monotonic bounds preserve the M51 offset-range calculation.
    """
    for _ in range(3):
        before = time.monotonic_ns()
        wall = time.time_ns()
        after = time.monotonic_ns()
        if after-before <= BRACKET_NS:
            break
    return before, wall, after


def clocks(folder):
    """Per-frame diagnostics. Run read() first to validate chronology and grid."""
    last = None
    for row in previous.rows(Path(folder)/"observer.csv", COLUMNS):
        seq, wall, mono, span, duration, late = map(int, row[:6])
        yield dict(seq=seq, offset_ns=wall-mono, end_offset_ns=wall+span-mono-duration,
                   error_ns=abs(duration-span), late_ns=late, gap_ns=mono-last if last else 0)
        last = mono+duration


def read(folder):
    trace, lives, stats = previous.read(folder)
    # The whole-trial maximum offset range is authoritative, even for a step
    # between frames. Span disagreement is an additional diagnostic only.
    max_error = max_gap = 0
    for row in clocks(folder):
        max_error = max(max_error, row["error_ns"])
        max_gap = max(max_gap, row["gap_ns"])
    return trace, lives, stats | dict(max_frame_clock_ns=max_error, max_mono_gap_ns=max_gap)


def collect(listener, output, lifecycle, mode="W"):
    """The A/H/P controls are only for isolated cost measurements, never for replay."""
    check(mode in ("A", "H", "P", "W"), "unexpected control")
    writer, log = (csv.writer(stream, lineterminator="\n") for stream in (output, lifecycle))
    writer.writerow(COLUMNS)
    log.writerow(LIFECYCLE)
    registry = previous.Registry()
    pending, active, values = {}, {}, {}
    seq = polls = 0

    def scan(due=None, marker=""):
        nonlocal seq, polls
        changes = []
        mono, wall, _ = stamp()
        if mode in ("P", "W"):
            for channel, item in active.items():
                pair = previous.counters(item[0])
                if pair != values.get(channel, (0, 0)):
                    arm, _, gen, _, _ = item[1]
                    changes.append(f"{arm[0].upper()}{gen}:{pair[0]}:{pair[1]}")
                    values[channel] = pair
            polls += len(active)
        _, stop, end = stamp()
        row = (seq, wall, mono, stop-wall, end-mono, mono-due if due else 0,
               time.process_time_ns(), len(active), marker or "|".join(changes))
        if mode == "W":
            writer.writerow(row)
        seq += 1
        return mono

    def message(channel):
        data, fds, flags, _ = socket.recv_fds(channel, 128, 2, socket.MSG_CMSG_CLOEXEC)
        try:
            check(data and not flags & (socket.MSG_TRUNC | socket.MSG_CTRUNC), "EOF or truncated control packet")
            if channel in pending:
                check(len(fds) == 1 and mode != "A", "expected one descriptor")
                spec = previous.accept_fd(channel, data, fds[0])
                registry.register(*spec)
                check(all(item[1][3] != spec[3] for item in active.values()), "active port reused")
                active[channel] = fds.pop(), spec, time.time_ns(), time.monotonic_ns(), seq
                del pending[channel]
                channel.sendall(b"ok")
            else:
                check(not fds and data == b"close", "invalid close")
                fd, spec, opened, mono, first = active.pop(channel)
                values.pop(channel, None)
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
        output.flush()
        print("ready", flush=True)
        cpu = time.process_time_ns()
        while True:
            readers = [sys.stdin, listener, *pending, *active]
            ready, _, _ = select.select(readers, [], [], max(0, (due-time.monotonic_ns())/1e9))
            if sys.stdin in ready:
                check(not active and not pending and listener not in ready, "unreleased registrations")
                registry.finish()
                scan(marker="end")
                output.flush()
                lifecycle.flush()
                print(time.process_time_ns()-cpu, seq, polls, flush=True)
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


def watch(folder):
    return _watch(folder, "W")


@contextmanager
def _watch(folder, mode):
    root = Path(folder).resolve(strict=True)
    tmp = tempfile.gettempdir()
    if len(os.fsencode(tmp)) > 70:
        tmp = "/tmp"
    with tempfile.TemporaryDirectory(prefix="m53-", dir=tmp) as private, \
            (root/"observer.csv").open("x") as out, (root/"lifecycle.csv").open("x") as log:
        path = str(Path(private).absolute()/"control")
        fds = out.fileno(), log.fileno()
        cmd = [sys.executable, "-B", __file__, path, *map(str, fds), mode]
        with subprocess.Popen(cmd, pass_fds=fds, stdin=subprocess.PIPE, stdout=subprocess.PIPE) as proc:
            observer = previous.Observer(path, proc)
            try:
                if not select.select([proc.stdout], [], [], 10)[0] or proc.stdout.readline(256) != b"ready\n":
                    raise RuntimeError("M53 observer startup failed")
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
            observer.cpu_ns, observer.frames, observer.polls = map(int, proc.stdout.readline(128).split())


if __name__ == "__main__":
    try:
        with socket.socket(socket.AF_UNIX, socket.SOCK_SEQPACKET) as listener, \
                os.fdopen(int(sys.argv[2]), "w", newline="") as out, \
                os.fdopen(int(sys.argv[3]), "w", newline="") as life:
            listener.bind(sys.argv[1])
            listener.listen()
            collect(listener, out, life, sys.argv[4])
    except (ValueError, OSError) as exc:
        print(str(exc), flush=True)
        sys.exit(1)
