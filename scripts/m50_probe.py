"""Measure one dedicated Linux loopback test client without reading its reply."""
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
import termios
import time

from m49_watch import COLUMNS, Observer

PERIOD = 4_000_000


def next_scan(anchor, now):
    """Keep a monotonic grid and skip all elapsed slots."""
    return anchor if now < anchor else anchor + ((now-anchor)//PERIOD + 1)*PERIOD


def client_port(client):
    if sys.platform != "linux" or not isinstance(client, socket.socket):
        raise ValueError("M50 requires a Linux TCP socket")
    try:
        if (client.family == socket.AF_INET and client.type == socket.SOCK_STREAM and
                client.getsockopt(socket.SOL_SOCKET, socket.SO_PROTOCOL) == socket.IPPROTO_TCP):
            host, port = client.getsockname()
            peer, _ = client.getpeername()
            if host == peer == "127.0.0.1":
                return port
    except OSError as exc:
        raise ValueError("M50 requires a connected client") from exc
    raise ValueError("M50 requires a private IPv4 loopback client")


def collect(stream, fd, port):
    writer = csv.writer(stream, lineterminator="\n")
    writer.writerow(COLUMNS)
    previous = None
    seq = 0

    def scan(late):
        nonlocal seq, previous
        # Read counters only. The parent owns this socket and its blocking mode.
        start = time.time_ns()
        tx = struct.unpack("=i", fcntl.ioctl(fd, termios.TIOCOUTQ, bytes(4)))[0]
        rx = struct.unpack("=i", fcntl.ioctl(fd, termios.FIONREAD, bytes(4)))[0]
        span = time.time_ns()-start
        changed = previous != (tx, rx)
        writer.writerow((seq, start, span, late, time.process_time_ns(), 1, int(changed), 0, 0, 0, 0, 0))
        if changed:
            writer.writerow((seq, 0, 0, 0, 0, 0, 0, port, 1, tx, rx, 0))
            previous = (tx, rx)
        seq += 1

    scan(0)
    print("ready", flush=True)
    line = sys.stdin.buffer.readline(32)
    if not line:
        return
    anchor = int(line)
    deadline = next_scan(anchor, time.monotonic_ns())
    print("aligned", flush=True)
    while True:
        if select.select([sys.stdin], [], [], max(0, (deadline-time.monotonic_ns())/1e9))[0]:
            scan(0)
            return
        scan(max(0, time.monotonic_ns()-deadline))
        deadline = next_scan(anchor, time.monotonic_ns())


@contextmanager
def watch(path: Path, client: socket.socket):
    """The caller keeps the connection open and exclusive for the entire window."""
    port = client_port(client)
    with Path(path).open("x") as stream:
        out, fd = stream.fileno(), client.fileno()
        cmd = [sys.executable, "-B", __file__, str(out), str(fd), str(port)]
        with subprocess.Popen(cmd, pass_fds=(out, fd), stdin=subprocess.PIPE, stdout=subprocess.PIPE) as proc:
            observer = Observer(proc)
            try:
                observer.expect(b"ready\n")
                yield observer
                if not observer.aligned:
                    raise ValueError("M50 missing window alignment")
            finally:
                proc.stdin.close()
                try:
                    proc.wait(timeout=10)
                except subprocess.TimeoutExpired:
                    proc.kill()
                    raise
            if proc.returncode:
                raise RuntimeError("M50 sampler failed")


if __name__ == "__main__":
    with os.fdopen(int(sys.argv[1]), "w", newline="") as output:
        collect(output, int(sys.argv[2]), int(sys.argv[3]))
