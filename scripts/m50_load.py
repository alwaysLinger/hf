"""Paced, independent PING and optional /tmp fdatasync controls for M50."""
from contextlib import ExitStack, contextmanager
import csv
import os
from pathlib import Path
import select
import socket
import subprocess
import sys
import tempfile
import time


def ping(client):
    client.sendall(b"*1\r\n$4\r\nPING\r\n")
    reply = b""
    while len(reply) < 7:
        chunk = client.recv(7-len(reply))
        if not chunk:
            raise RuntimeError("M50 incomplete PONG")
        reply += chunk
    if reply != b"+PONG\r\n":
        raise RuntimeError("M50 unexpected PONG")
    return len(reply)


def write_sync(fd, seq):
    block = (seq+1).to_bytes(8, "little") * 512
    n = os.pwrite(fd, block, 0)
    if n != len(block):
        raise RuntimeError("M50 short write")
    os.fdatasync(fd)
    return n


def record(stream, anchor_ns, duration_ms, period_ms, action):
    writer = csv.writer(stream, lineterminator="\n")
    writer.writerow(("seq", "scheduled_ns", "start_ns", "end_ns", "result"))
    period = period_ms * 1_000_000
    stop = anchor_ns + duration_ms * 1_000_000
    completed = 0
    while True:
        # Choose a future slot directly. Never issue a backlog after an overrun.
        now = time.monotonic_ns()
        seq = max(0, (now-anchor_ns+period-1)//period)
        scheduled = anchor_ns + seq*period
        if scheduled >= stop:
            break
        start = now
        while start < scheduled:
            time.sleep((scheduled-start)/1e9)
            start = time.monotonic_ns()
        if start >= min(scheduled+period, stop):
            continue
        result = action(seq)
        end = time.monotonic_ns()
        writer.writerow((seq, scheduled, start, end, result))
        completed += 1
    if not completed:
        raise RuntimeError("M50 no workload samples")
    return completed


def collect(stream, kind, port, duration_ms):
    with ExitStack() as stack:
        if kind == "sync":
            fd = stack.enter_context(tempfile.TemporaryFile(dir="/tmp")).fileno()
            write_sync(fd, -1)
            period, action = 50, lambda seq: write_sync(fd, seq)
            print("ready", flush=True)
        else:
            client = stack.enter_context(socket.create_connection(("127.0.0.1", port), timeout=3))
            period, action = 10, lambda seq: ping(client)
            print("ready", client.getsockname()[1], flush=True)
        line = sys.stdin.buffer.readline(32)
        if line:
            count = record(stream, int(line), duration_ms, period, action)
            stream.flush()
            print("done", count, flush=True)


def number(line, prefix):
    value = line.removeprefix(prefix).removesuffix(b"\n")
    if not (line.startswith(prefix) and line.endswith(b"\n") and value.isdigit() and int(value) > 0):
        raise RuntimeError("M50 invalid workload response")
    return int(value)


@contextmanager
def worker(path, port, duration_ms, report):
    with path.open("x", newline="") as stream:
        fd = stream.fileno()
        cmd = [sys.executable, "-B", __file__, str(fd), path.stem, str(port), str(duration_ms)]
        with subprocess.Popen(cmd, pass_fds=(fd,), stdin=subprocess.PIPE, stdout=subprocess.PIPE) as proc:
            try:
                if not select.select([proc.stdout], [], [], 15)[0]:
                    raise RuntimeError(f"M50 {path.stem} startup timeout")
                line = proc.stdout.readline(32)
                if path.stem == "ping":
                    report["ping_port"] = number(line, b"ready ")
                    if report["ping_port"] > 65535:
                        raise RuntimeError("M50 invalid reference port")
                elif line != b"ready\n":
                    raise RuntimeError(f"M50 {path.stem} startup failed")
                yield proc
                if proc.wait(timeout=10):
                    raise RuntimeError(f"M50 {path.stem} failed")
                report[path.stem+"_count"] = number(proc.stdout.readline(32), b"done ")
            finally:
                if proc.poll() is None:
                    proc.kill()
                    proc.wait()


@contextmanager
def workload(folder, port, duration_ms, sync):
    """Yield a single-use start callback and port report. Counts arrive on exit."""
    root = Path(folder).resolve(strict=True)
    if (Path("/dev/shm") not in root.parents or not root.is_dir() or
            type(port) is not int or not 0 < port <= 65535 or
            type(duration_ms) is not int or duration_ms <= 0 or type(sync) is not bool):
        raise ValueError("invalid M50 workload parameters")
    paths = [root/"ping.csv"] + ([root/"sync.csv"] if sync else [])
    for path in paths:
        if os.path.lexists(path):
            raise FileExistsError(path)
    with ExitStack() as stack:
        report = {}
        procs = [stack.enter_context(worker(path, port, duration_ms, report)) for path in paths]
        started = False

        def start(anchor_ns):
            nonlocal started
            if started or type(anchor_ns) is not int or not 0 < anchor_ns < 2**63:
                raise ValueError("invalid M50 workload anchor")
            started = True
            for proc in procs:
                proc.stdin.write(f"{anchor_ns}\n".encode())
                proc.stdin.flush()

        yield start, report
        if not started:
            raise ValueError("M50 missing workload anchor")


if __name__ == "__main__":
    with os.fdopen(int(sys.argv[1]), "w", newline="") as output:
        collect(output, sys.argv[2], int(sys.argv[3]), int(sys.argv[4]))
