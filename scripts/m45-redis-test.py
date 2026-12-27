"""Check finish correlation offline. --live adds a dedicated loopback Redis."""
import argparse
from contextlib import ExitStack
import subprocess
import time
import unittest

from m45_redis import Connection, EVENT, LIMIT, Recorder, SCRIPT, SOURCE, identify, keys, match


class Correlation(unittest.TestCase):
    def test_command_identity(self):
        mid = "c3-detail-0-post12-000151-02"
        self.assertEqual(keys(mid)[0], b"m42:17|job|"+mid.encode())
        args = [b"evalsha", SCRIPT, b"3", *keys(mid), b"finish", mid.encode(),
                b"synthetic", b"done", b"0", b"60000"]
        self.assertEqual(identify(args), mid)
        for index in (0, 1, 2, 3, 4, 5, 6, 9, 10, 11):
            with self.assertRaises(ValueError):
                identify(args[:index]+[b"wrong"]+args[index+1:])

    def test_missing_or_ambiguous_events(self):
        a = ("a", b"client1", 1_000_001)
        b = ("b", b"client2", 1_000_002)
        x = ("a", b"client1", 1, 0)
        y = ("b", b"client2", 1, 10)
        # Completion order can differ from the original HTTP worker order.
        self.assertEqual(match(["b", "a"], [a, b], [x, y]), {"a": (1_000_001, 0), "b": (1_000_002, 10)})
        for monitor, log in (
            ([a], [x, y]), ([a, b], [y]), ([a, a], [x, x]), ([a, b], [y, x]),
            ([a, b], [x, ("b", b"another", 1, 10)]), ([a, b], [x, ("b", b"client2", 50, 10)]),
            ([a, b], [x, ("b", b"client2", 1, -1)]),
        ):
            with self.assertRaises(ValueError):
                match(["a", "b"], monitor, log)

    def test_overflow_and_lost_fences(self):
        class Control:
            def call(self, *args):
                return self.rows

        recorder = Recorder(0)
        recorder.control = Control()
        recorder.start = b"a"
        fence = [0, 1, 1, [b"PING", b"a"], b"client", b""]
        for rows in ([fence]*LIMIT, [fence], [], [fence, fence]):
            recorder.control.rows = rows
            with self.assertRaises(ValueError):
                recorder.read_log(b"b")


def docker(*args):
    return subprocess.check_output(["docker", *args], text=True, timeout=90).strip()


def calibrate(stack, port, client):
    # Busy work is bounded and confined to this temporary test server.
    # Compare EVAL's monitor timestamp against TIME inside the script.
    observer = Connection(stack, port)
    assert observer.call("MONITOR") == b"OK"
    script = ("local a=redis.call('TIME'); local n=0; for i=1,2000000 do n=n+i end; "
              "return {a,redis.call('TIME')}")
    first, last = client.call("EVAL", script, 0)
    assert first == last  # TIME returns a single frozen command time.
    outer, enter, leave = [EVENT.fullmatch(observer.read()) for _ in range(3)]
    assert outer and b'"EVAL"' in outer[4]
    assert all(m and m.groups()[2:] == (b"lua", b'"TIME"') for m in (enter, leave))
    start, a, b = [int(m[1])*1_000_000+int(m[2]) for m in (outer, enter, leave)]
    command_time = int(first[0])*1_000_000+int(first[1])
    assert command_time <= start <= a and b-a >= 1000
    log = client.call("SLOWLOG", "GET", 32)
    durations = [entry[2] for entry in log if entry[3][0] == b"EVAL"]
    assert len(durations) == 1 and durations[0] >= 1000
    print(f"M45 Redis calibration: command to MONITOR {start-command_time} us, "
          f"inner interval {b-a} us, SLOWLOG {durations[0]} us")


def live():
    with ExitStack() as stack:
        cid = docker("run", "--rm", "-d", "-p", "127.0.0.1::6379", "redis:8.0",
                     "redis-server", "--save", "", "--slowlog-log-slower-than", "0")
        stack.callback(docker, "stop", cid)
        port = int(docker("port", cid, "6379/tcp").split(":")[1])
        for _ in range(80):
            try:
                with ExitStack() as test:
                    if Connection(test, port).call("PING") == b"PONG":
                        break
            except (OSError, ValueError):
                pass
            time.sleep(.1)
        else:
            raise RuntimeError("M45 Redis test server not ready")
        client = Connection(stack, port)
        assert b"redis_version:8.0." in client.call("INFO", "server")
        with ExitStack() as clocks:
            calibrate(clocks, port, client)
        assert client.call("SCRIPT", "LOAD", SOURCE.read_bytes()) == SCRIPT
        settings = ("CONFIG", "GET", "slowlog-log-slower-than", "slowlog-max-len")
        before = client.call(*settings)
        for run in range(2):
            with Recorder(port) as recorder:
                for tick, count in enumerate((12, 4)):
                    ids = [f"c{run}-detail-0-pre12-{tick:06d}-{i:02d}" for i in range(count)]
                    for mid in reversed(ids):
                        job = keys(mid)[0]
                        client.call("HSET", job, "state", "running", "ticket", "test", "at", 9999999999999)
                        status = client.call("evalsha", SCRIPT, 3, *keys(mid), "finish", mid, "test", "done", 0, 60000)
                        assert status == [b"ok"] and client.call("PING") == b"PONG"
                    result = recorder.collect(ids)
                    assert set(result) == set(ids)
                try:
                    recorder.collect(ids)
                except ValueError as exc:
                    assert "duplicate IDs" in str(exc)
                else:
                    raise AssertionError("accepted repeated IDs")
            assert client.call(*settings) == before
    print("M45 Redis: 32 real finishes, four batches and restored settings verified")


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--live", action="store_true")
    args = parser.parse_args()
    if not __debug__:
        raise RuntimeError("assertions required")
    if not unittest.main(argv=["redis"], exit=False, verbosity=2).result.wasSuccessful():
        raise SystemExit(1)
    if args.live:
        live()
