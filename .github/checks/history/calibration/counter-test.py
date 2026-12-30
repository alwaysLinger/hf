"""Check a trusted observer candidate against the original 24-socket workload.

Set PYTHONPATH to the original, verified scripts directory. Supply the absolute
path of the candidate m51_observer.py. Only --bench NEW_JSON runs the timed
experiment. --replay JSON checks the raw measurements without opening sockets.
"""
import argparse
from contextlib import contextmanager, ExitStack
import errno
from hashlib import sha256
import importlib.util
import json
import os
from pathlib import Path
import platform
import resource
import socket
from statistics import median
import struct
import termios
import time
from unittest.mock import patch

import m51_observer as original

SOCKETS, WARMUP, FRAMES = 24, 32, 256
BLOCKS = ("ABBA", "BAAB")*8
METRICS = ("process_ns", "system_ns", "user_ns", "wall_ns")
# Alternating empty and nonempty queues, with distinct nonzero values.
DATA = [bytes([i])*(i+6 if i % 2 else 0) for i in range(SOCKETS)]


def check(ok, detail):
    if not ok:
        raise ValueError("queue counter: " + detail)


@contextmanager
def connections():
    with ExitStack() as stack:
        listener = stack.enter_context(socket.socket())
        # Limit the advertised receive window so the TX test can leave some
        # client bytes queued without depending on when an ACK arrives.
        listener.setsockopt(socket.SOL_SOCKET, socket.SO_RCVBUF, 4096)
        listener.bind(("127.0.0.1", 0))
        listener.listen()
        listener.settimeout(5)
        clients, servers = [], []
        for data in DATA:
            client = stack.enter_context(socket.create_connection(listener.getsockname(), timeout=5))
            server = stack.enter_context(listener.accept()[0])
            server.settimeout(5)
            if data:
                server.sendall(data)
                check(client.recv(len(data), socket.MSG_PEEK) == data, "incomplete setup")
            clients.append(client)
            servers.append(server)
        yield clients, servers


def failure_cases(module, fd):
    # The first ioctl succeeds in the second and third cases. Reusing its
    # integer for the next result must not mask an error on either side.
    for bad, expected in (("tx", ValueError), ("rx", ValueError), ("read", OSError)):
        def ioctl(target, op, buf, *args, **kwargs):
            check(target == fd and op in (termios.TIOCOUTQ, termios.FIONREAD), "unexpected ioctl")
            kind = "tx" if op == termios.TIOCOUTQ else "rx"
            if bad == "read" and kind == "rx":
                raise OSError(errno.EIO, "injected read failure")
            value = struct.pack("=i", -1 if kind == bad else 23)
            if isinstance(buf, bytes):
                return value
            memoryview(buf).cast("B")[:] = value
            return 0

        with patch.object(module.fcntl, "ioctl", ioctl):
            try:
                module.counters(fd)
            except expected as exc:
                if isinstance(exc, OSError):
                    check(exc.errno == errno.EIO, "unexpected ioctl failure")
            else:
                raise ValueError("accepted an invalid " + bad + " counter")
        check(module.counters(fd) == (0, 0), "stale value after failure")


def controls(modules):
    with connections() as (clients, servers):
        fds = [c.fileno() for c in clients]
        closed = os.dup(fds[0])
        os.close(closed)
        for module in modules.values():
            try:
                module.counters(closed)
            except OSError as exc:
                check(exc.errno == errno.EBADF, "wrong closed-FD error")
            else:
                raise ValueError("accepted a closed FD")
            failure_cases(module, fds[0])
            for indices in (range(SOCKETS), reversed(range(SOCKETS))):
                for i in indices:
                    check(module.counters(fds[i]) == (0, len(DATA[i])), "stale queue across sockets")

        # The server does not read until after both implementations have polled.
        # ACK timing can change TX, so check the invariant, not exact equality.
        payload = b"x"*65536
        clients[1].setsockopt(socket.SOL_SOCKET, socket.SO_SNDBUF, len(payload)*2)
        clients[1].sendall(payload)
        for module in modules.values():
            tx, rx = module.counters(fds[1])
            check(len(DATA[1]) < tx <= len(payload) and rx == len(DATA[1]), "mixed TX/RX")
            check(module.counters(fds[0]) == (0, 0), "stale TX")
        received = bytearray()
        while len(received) < len(payload):
            part = servers[1].recv(len(payload)-len(received))
            check(part, "early EOF")
            received.extend(part)
        check(received == payload, "outgoing data changed")
        for i, data in enumerate(DATA):
            if data:
                check(clients[i].recv(len(data)) == data, "incoming data changed")
            for module in modules.values():
                check(module.counters(fds[i])[1] == 0, "stale RX")


def stamp():
    usage = resource.getrusage(resource.RUSAGE_SELF)
    return dict(process_ns=time.process_time_ns(), system_ns=round(usage.ru_stime*1e9),
                user_ns=round(usage.ru_utime*1e9), wall_ns=time.perf_counter_ns())


def poll(counter, sockets, count):
    for _ in range(count):
        for fd, expected in sockets:
            if counter(fd) != expected:
                raise ValueError("unexpected queue length during benchmark")


def measure(modules):
    # No traffic changes during the timing loop. The same comparison is
    # performed for both implementations. File output occurs after shutdown.
    rows = []
    with connections() as (clients, _):
        sockets = [(c.fileno(), (0, len(b))) for c, b in zip(clients, DATA, strict=True)]
        for name in BLOCKS[0]:
            poll(modules[name].counters, sockets, WARMUP)
        for block in BLOCKS:
            for name in block:
                before = stamp()
                poll(modules[name].counters, sockets, FRAMES)
                rows.append(dict(arm=name, before=before, after=stamp()))
    return rows


def spread(values):
    center = median(values)
    return dict(median=center, mad=median(abs(v-center) for v in values))


def summarize(rows):
    """Median absolute deviation measures spread, not a confidence interval."""
    previous, values = None, {m: [] for m in METRICS}
    for row, name in zip(rows, "".join(BLOCKS), strict=True):
        check(row["arm"] == name, "wrong order")
        before, after = row["before"], row["after"]
        for key in METRICS:
            a, b = before[key], after[key]
            check(type(a) is int and type(b) is int and 0 <= a <= b and
                  (previous is None or a >= previous[key]), "invalid clock " + key)
            check(b > a or key in ("user_ns", "system_ns"), "empty interval")
            values[key].append((b-a)/FRAMES)
        previous = after
    result = {}
    for key, samples in values.items():
        # Each contrast uses both observations from each arm in the same
        # four-run block. Pairing does not depend on either measured time.
        a, b, differences = [], [], []
        for i, order in enumerate(BLOCKS):
            for j, name in enumerate(order):
                (a if name == "A" else b).append(samples[4*i+j])
            differences.append(median(b[-2:])-median(a[-2:]))
        result[key] = dict(A=spread(a), B=spread(b), paired_B_minus_A=spread(differences),
                           B_lower_blocks=sum(d < 0 for d in differences))
    return result


def digest(path):
    return sha256(path.read_bytes()).hexdigest()


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("candidate", type=Path)
    modes = parser.add_mutually_exclusive_group()
    modes.add_argument("--bench", type=Path)
    modes.add_argument("--replay", type=Path)
    args = parser.parse_args()
    source = Path(original.__file__)
    script = Path(__file__).resolve()
    check(args.candidate.is_absolute() and args.candidate.is_file() and not args.candidate.is_symlink()
          and not source.samefile(args.candidate), "expected an independent absolute candidate path")
    protocol = dict(sockets=SOCKETS, rx_bytes=list(map(len, DATA)), warmup_frames_per_run=WARMUP,
                    warmup=BLOCKS[0], frames_per_run=FRAMES, blocks=list(BLOCKS),
                    sha256=dict(A=digest(source), B=digest(args.candidate), script=digest(script)))
    if args.replay:
        result = json.loads(args.replay.read_bytes())
        check(result["protocol"] == protocol and result["ns_per_frame"] == summarize(result["raw"]),
              "protocol or summary mismatch")
        output = args.replay
    else:
        if args.bench:
            target = args.bench.resolve()
            check(not os.path.lexists(args.bench) and target.parent.is_dir()
                  and not any((p/".git").exists() and p in target.parents for p in script.parents),
                  "use a new output outside the checkout")
        spec = importlib.util.spec_from_file_location("candidate_observer", args.candidate)
        candidate = importlib.util.module_from_spec(spec)
        spec.loader.exec_module(candidate)
        modules = dict(A=original, B=candidate)
        controls(modules)
        print("Counter controls passed on 24 loopback connections")
        if not args.bench:
            return
        raw = measure(modules)
        result = dict(protocol=protocol, raw=raw, ns_per_frame=summarize(raw),
                      host=dict(python=platform.python_version(), kernel=platform.release(),
                                machine=platform.machine(), cpus=sorted(os.sched_getaffinity(0))))
        output = args.bench
        with output.open("x") as stream:
            json.dump(result, stream, indent=2, sort_keys=True, allow_nan=False)
            stream.write("\n")
    print(json.dumps(result["ns_per_frame"], sort_keys=True))
    print("SHA256", digest(output))


if __name__ == "__main__":
    main()
