"""Match Redis 8 MONITOR times and SLOWLOG durations on a disposable instance.

MONITOR timestamps the command on the server execution path, not at socket
arrival. SLOWLOG excludes network I/O. Raw arguments stay in memory only.
"""
from contextlib import ExitStack
from hashlib import sha1
from pathlib import Path
import re
import secrets
import socket

LIMIT = 4096
SOURCE = Path(__file__).resolve().parents[1]/"src/queue/reliable/transition.lua"
SCRIPT = sha1(SOURCE.read_bytes(), usedforsecurity=False).hexdigest().encode()
EVENT = re.compile(rb'^([0-9]+)\.([0-9]{6}) \[0 ([^]]+)\] (.*)$')


def check(ok, reason):
    if not ok:
        raise ValueError("M45 Redis: "+reason)


class Connection:
    """RESP2 subset used by the test observer, with bounded blocking reads."""

    def __init__(self, stack, port):
        self.sock = stack.enter_context(socket.create_connection(("127.0.0.1", port), timeout=10))
        self.reader = stack.enter_context(self.sock.makefile("rb"))

    def read(self):
        line = self.reader.readline(1 << 20)
        check(line.endswith(b"\r\n"), "incomplete reply")
        kind, data = line[:1], line[1:-2]
        if kind == b"+":
            return data
        if kind == b":":
            return int(data)
        if kind == b"*":
            return [self.read() for _ in range(int(data))]
        if kind == b"$":
            n = int(data)
            check(0 <= n <= 1 << 20, "unexpected bulk length")
            reply = self.reader.read(n+2)
            check(len(reply) == n+2 and reply.endswith(b"\r\n"), "truncated bulk reply")
            return reply[:-2]
        raise ValueError("M45 Redis: unexpected command reply")

    def call(self, *args):
        fields = [s if isinstance(s, bytes) else str(s).encode() for s in args]
        self.sock.sendall(b"*%d\r\n" % len(fields) +
                          b"".join(b"$%d\r\n" % len(s)+s+b"\r\n" for s in fields))
        return self.read()


def keys(mid):
    # As in the paired driver, even/odd ticks share their partition input.
    _, tick, worker = mid.rsplit("-", 2)
    route = f"shop-{int(tick)//2:06d}-{int(worker):02d}"
    h = 2166136261
    for char in route.encode():
        h = (h ^ char)*16777619 & 0xffffffff
    prefix = f"m42:{16+h%16}".encode()
    return [prefix+b"|job|"+mid.encode(), prefix+b"|due", prefix+b"|dead"]


def identify(args):
    check(len(args) == 12 and args[0].lower() == b"evalsha" and
          args[1:3] == [SCRIPT, b"3"] and args[6] == b"finish" and
          args[9:] == [b"done", b"0", b"60000"], "unexpected finish")
    mid = args[7].decode("ascii")
    check(args[3:6] == keys(mid), "wrong finish partition")
    return mid


def match(ids, observed, slow):
    check(len(observed) == len(slow) == len(ids), "incomplete finish count")
    result = {}
    for (mid, address, when), (name, client, second, duration) in zip(observed, slow, strict=True):
        check(name == mid and address == client and mid not in result, "ambiguous finish")
        check(when > 0 and duration >= 0 and abs(when//1_000_000-second) <= 1+duration//1_000_000,
              "inconsistent server time")
        result[mid] = when, duration
    check(result.keys() == set(ids), "unexpected finish IDs")
    return result


class Recorder:
    """One online window on an isolated loopback Redis. Resets its slow log."""

    def __init__(self, port):
        self.port = port

    def __enter__(self):
        self.stack = ExitStack()
        try:
            self.control = Connection(self.stack, self.port)
            self.monitor = Connection(self.stack, self.port)
            saved = self.control.call("CONFIG", "GET", "slowlog-log-slower-than", "slowlog-max-len")
            check(len(saved) == 4, "missing slowlog settings")
            self.stack.callback(self.configure, *saved)
            self.configure("slowlog-max-len", LIMIT, "slowlog-log-slower-than", 0)
            check(self.monitor.call("MONITOR") == b"OK", "monitor unavailable")
            self.seen = set()
            self.begin()
            return self
        except BaseException:
            self.stack.close()
            raise

    def __exit__(self, *exc):
        self.stack.close()

    def configure(self, *settings):
        check(self.control.call("CONFIG", "SET", *settings) == b"OK", "slowlog configuration")

    def fence(self):
        label = secrets.token_hex(12).encode()
        check(self.control.call("PING", label) == label, "ping fence")
        return label

    def begin(self):
        check(self.control.call("SLOWLOG", "RESET") == b"OK", "slowlog reset")
        self.start = self.fence()

    def read_monitor(self, end):
        observed = []
        started = False
        # Continuous PING traffic could otherwise hide a missing fence from
        # the socket idle timeout. A full slow log already invalidates a batch.
        for _ in range(2*LIMIT):
            event = self.monitor.read()
            if event.endswith(b'"PING" "'+self.start+b'"'):
                check(not started, "repeated start")
                started = True
            elif event.endswith(b'"PING" "'+end+b'"'):
                check(started, "missing monitor fence")
                return observed
            elif b'"finish"' in event:
                record = EVENT.fullmatch(event)
                check(record and started, "invalid monitor event")
                sec, us, address, command = record.groups()
                args = command[1:-1].split(b'" "')
                observed.append((identify(args), address, int(sec)*1_000_000+int(us)))
        raise ValueError("M45 Redis: missing monitor end")

    def read_log(self, end):
        entries = self.control.call("SLOWLOG", "GET", LIMIT)
        check(len(entries) < LIMIT, "slowlog overflow")
        started, finished = False, False
        calls = []
        for _, second, duration, args, client, _ in reversed(entries):
            if args == [b"PING", self.start]:
                check(not started, "repeated slowlog fence")
                started = True
            elif args == [b"PING", end]:
                check(started and not finished, "missing slowlog fence")
                finished = True
            elif len(args) > 6 and args[6] == b"finish":
                check(started and not finished, "finish outside batch")
                calls.append((identify(args), client, second, duration))
        check(finished, "missing slowlog end")
        return calls

    def collect(self, ids):
        check(len(ids) == len(set(ids)) > 0 and not self.seen.intersection(ids), "duplicate IDs")
        end = self.fence()
        observed = self.read_monitor(end)
        slow = self.read_log(end)
        result = match(ids, observed, slow)
        self.seen.update(ids)
        self.begin()
        return result
