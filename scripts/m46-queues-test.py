"""Check M46 queue evidence offline. --live calibrates on a disposable Redis."""
import argparse
from contextlib import ExitStack
import csv
from pathlib import Path
import socket
import subprocess
import tempfile
import time
import unittest

from m46_queues import COLUMNS, local, overlap, read, watch


class Evidence(unittest.TestCase):
    def setUp(self):
        directory = tempfile.TemporaryDirectory()
        self.addCleanup(directory.cleanup)
        self.path = Path(directory.name)/"samples.csv"
        self.rows = [[0, 100, 1, 7, 10, 0, 0, 0, 0, 0, 0],
                     [1, 150, 1, 8, 10, 3, 11, 12, 4, 13, 14],
                     [2, 200, 1, 7, 10, 4, 21, 22, 3, 23, 24],
                     [3, 250, 1, 9, 10, 0, 0, 0, 0, 0, 0]]

    def load(self, rows, header=COLUMNS):
        with self.path.open("w", newline="") as stream:
            writer = csv.writer(stream)
            writer.writerow(header)
            writer.writerows(rows)
        return read(self.path, 120, 240)

    def test_endpoints_and_gaps(self):
        samples, stats = self.load(self.rows)
        self.assertEqual(stats["n"], 4)
        self.assertEqual(stats["max_gap_ns"], 50)
        self.assertEqual(overlap(samples, 151, 210),
                         dict(n=2, inside=1, app_tx=21, app_rx=22, redis_tx=23, redis_rx=24))
        self.assertEqual(overlap(samples, 160, 200),
                         dict(n=0, inside=0, app_tx=None, app_rx=None, redis_tx=None, redis_rx=None))
        self.assertEqual(overlap(samples, 100, 110)["app_rx"], 0)

    def test_reject_damaged_input(self):
        for rows in ([], self.rows[1:], self.rows[:-1], self.rows[:1]+self.rows[2:]):
            with self.assertRaises(ValueError):
                self.load(rows)
        with self.assertRaises(ValueError):
            self.load(self.rows, COLUMNS[::-1])
        for column, value in ((0, 0), (1, 109), (2, 9), (3, 11), (4, 0), (5, 0),
                              (6, -1), (7, 1 << 40), (8, 0), (9, -1), (10, "1.0")):
            with self.subTest(column=column), self.assertRaises(ValueError):
                rows = [x[:] for x in self.rows]
                rows[1][column] = value
                self.load(rows)
        with self.assertRaises(ValueError):
            self.load([r[:5]+[0]*6 for r in self.rows])

    def test_refuse_invalid_target_and_overwrite(self):
        for port, cid in [(0, "a"*64), (6379, "--help")]:
            with self.assertRaises(ValueError), watch(self.path, port, cid):
                self.fail("unexpected endpoint")
        self.path.write_text("keep")
        with self.assertRaises(FileExistsError), watch(self.path, 6379, "a"*64):
            self.fail("existing output")
        self.assertEqual(self.path.read_text(), "keep")

    def test_only_established_clients_to_published_ipv4(self):
        self.path.write_text("""sl local_address rem_address st tx_queue rx_queue
0: 0100007F:AD00 0100007F:ABCD 01 0000000A:000000FA
1: 0100007F:AD01 0100007F:ABCD 06 0000000A:000000FA
2: 0100007F:ABCD 0100007F:AD01 01 0000000A:000000FA
3: 0100007F:AD02 0200007F:ABCD 01 0000000A:000000FA
4: 0100007F:AD03 0100007F:ABCE 01 0000000A:000000FA
5: 0000000000000000FFFF00000100007F:AD04 0000000000000000FFFF00000100007F:ABCD 01 00000001:00000002
""")
        self.assertEqual(local([self.path], 0xABCD), (2, 11, 252))


def docker(*args):
    return subprocess.check_output(["docker", *args], text=True, timeout=90).strip()


def live():
    with ExitStack() as stack:
        cid = docker("run", "--rm", "-d", "-p", "127.0.0.1::6379", "redis:8.0",
                     "redis-server", "--save", "")
        stack.callback(docker, "rm", "-fv", cid)
        port = int(docker("port", cid, "6379/tcp").split(":")[1])
        ping = b"*1\r\n$4\r\nPING\r\n"
        for _ in range(100):
            try:
                client = stack.enter_context(socket.create_connection(("127.0.0.1", port), timeout=5))
                client.sendall(ping)
                if client.recv(7, socket.MSG_WAITALL) == b"+PONG\r\n":
                    break
            except OSError:
                pass
            time.sleep(.1)
        else:
            raise RuntimeError("M46 calibration Redis not ready")
        file = Path(stack.enter_context(tempfile.TemporaryDirectory()))/"queues.csv"
        # A failed window must unwind before the next collection begins.
        class Interrupted(Exception):
            pass
        try:
            with watch(file.with_name("interrupted.csv"), port, cid):
                raise Interrupted()
        except Interrupted:
            pass
        with watch(file, port, cid):
            # Stop only the disposable Redis server. Leave the collector running.
            docker("kill", "--signal=STOP", cid)
            try:
                client.sendall(ping)
                start = time.time_ns()
                time.sleep(.5)
                middle = time.time_ns()
            finally:
                docker("kill", "--signal=CONT", cid)
            time.sleep(.5)
            end = time.time_ns()
            if client.recv(7, socket.MSG_WAITALL) != b"+PONG\r\n":
                raise RuntimeError("M46 calibration lost reply")
        samples, stats = read(file, start, end)
        if not (any(start <= a and b <= middle and rx >= len(ping) for a, b, *_, rx in samples)
                and any(middle <= a and b <= end and rx >= 7 for a, b, _, _, rx, *_ in samples)):
            raise RuntimeError("M46 did not see queued request and unread reply")
        print("M46 Redis queue calibration: request and reply observed", stats)


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--live", action="store_true")
    args = parser.parse_args()
    if not unittest.main(argv=["queues"], exit=False, verbosity=2).result.wasSuccessful():
        raise SystemExit(1)
    if args.live:
        live()
