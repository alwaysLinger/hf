"""M48 independent queue observer tests. --live uses a private loopback server."""
import argparse
import csv
from pathlib import Path
import socket
import tempfile
import time
import unittest

from m48_watch import COLUMNS, local, overlap, read, watch


class Evidence(unittest.TestCase):
    def setUp(self):
        directory = tempfile.TemporaryDirectory()
        self.addCleanup(directory.cleanup)
        self.path = Path(directory.name)/"watch.csv"
        self.rows = [
            [0, 100, 10, 0, 2, 0, 0, 0, 0, 0, 0],
            [1, 150, 10, 3, 6, 2, 2, 0, 0, 0, 0],
            [1, 0, 0, 0, 0, 0, 0, 123, 1, 7, 11],
            [1, 0, 0, 0, 0, 0, 0, 234, 1, 55, 57],
            [2, 200, 10, 2, 9, 2, 1, 0, 0, 0, 0],
            [2, 0, 0, 0, 0, 0, 0, 123, 1, 0, 0],
            [3, 250, 10, 4, 11, 1, 1, 0, 0, 0, 0],
            [3, 0, 0, 0, 0, 0, 0, 123, 0, 0, 0],
            [4, 300, 10, 0, 13, 1, 0, 0, 0, 0, 0],
        ]

        for row in self.rows:
            row.append(0)

    def load(self, rows, header=COLUMNS):
        with self.path.open("w", newline="") as stream:
            writer = csv.writer(stream, lineterminator="\n")
            writer.writerow(header)
            writer.writerows(rows)
        return read(self.path, 120, 290)

    def test_measured_absent_and_partial(self):
        trace, stats = self.load(self.rows)
        self.assertEqual((stats["n"], stats["inside"], stats["max_late_ns"]), (5, 3, 4))
        r = overlap(trace, 125, 260, 123)
        self.assertEqual((r["n"], r["inside"], r["tx"], r["rx"]), (2, 2, 7, 11))
        self.assertEqual((r["max_gap_ns"], r["max_blind_ns"]), (50, 60))
        self.assertEqual(overlap(trace, 150, 260, 234)["inside"], 3)
        self.assertEqual(overlap(trace, 200, 210, 123)["rx"], 0)
        self.assertEqual(overlap(trace, 150, 160, 123)["rx"], 11)
        for a, b, port, n in [(151, 200, 123, 1), (160, 200, 123, 0), (211, 260, 123, 0),
                              (119, 250, 567, 0), (153, 155, 123, 1)]:
            r = overlap(trace, a, b, port)
            self.assertEqual((r["n"], r["inside"], r["tx"], r["rx"]), (n, 0, None, None))
            self.assertEqual(r["max_blind_ns"], b-a)

    def test_corruption(self):
        data = self.rows
        with self.assertRaises(ValueError):
            self.load(data, COLUMNS[::-1])
        for rows in ([], data[1:], data[:-1], data[:2]+data[3:], data+[data[-1]]):
            with self.assertRaises(ValueError):
                self.load(rows)
        for line, column, value in ((0, 1, 116), (1, 1, 109), (1, 2, 0), (1, 3, -1),
                                    (1, 4, 1), (1, 5, 1), (1, 6, 3), (2, 0, 4), (2, 1, 1),
                                    (2, 7, 0), (2, 7, 65536), (3, 7, 123), (2, 8, 2),
                                    (2, 9, 2**32), (2, 10, "3.0"), (7, 7, 321), (7, 10, 1),
                                    (8, 3, 3), (8, 1, 289)):
            rows = [row[:] for row in data]
            rows[line][column] = value
            with self.subTest(line=line, column=column, value=value), self.assertRaises(ValueError):
                self.load(rows)

    def test_only_test_port_established_loopback(self):
        self.path.write_bytes(b"""sl local_address rem_address st tx_queue rx_queue
0: 0100007F:AD00 0100007F:ABCD 01 0000000A:000000FA
1: 0100007F:AD01 0100007F:ABCD 06 0000000A:000000FA
2: 0100007F:ABCD 0100007F:AD01 01 0000000A:000000FA
3: 0100007F:AD02 0200007F:ABCD 01 0000000A:000000FA
4: 0100007F:AD03 0100007F:ABCE 01 0000000A:000000FA
5: 0200007F:AD04 0100007F:ABCD 01 0000000A:000000FA
""")
        self.assertEqual(local(self.path, 0xABCD), {0xAD00: (10, 250)})

    def test_duplicate_during_proc_walk_is_missing(self):
        line = "0: 0100007F:AD00 0100007F:ABCD 01 0000000A:000000FA\n"
        self.path.write_text("sl local_address rem_address st tx_queue rx_queue\n"+line+line)
        self.assertIsNone(local(self.path, 0xABCD))
        self.path.write_text("sl local_address rem_address st tx_queue rx_queue\n"+line+line.replace("FA", "01"))
        self.assertIsNone(local(self.path, 0xABCD))

    def test_ambiguous_scan_does_not_reuse_old_values(self):
        gap = [2, 200, 10, 2, 9, 0, 0, 0, 0, 0, 0, 1]
        rows = self.rows[:4]+[gap]+self.rows[6:]
        trace, stats = self.load(rows)
        self.assertEqual(stats["ambiguous"], 1)
        self.assertIsNone(overlap(trace, 185, 225, 234)["tx"])
        self.assertEqual(overlap(trace, 250, 260, 234)["tx"], 55)
        for index, value in ((5, 1), (6, 1), (11, 2)):
            changed = gap.copy()
            changed[index] = value
            with self.assertRaises(ValueError):
                self.load(self.rows[:4]+[changed]+self.rows[6:])

    def test_no_overwrite_or_invalid_port(self):
        for port in [0, -1, 65536]:
            with self.assertRaises(ValueError), watch(self.path, port):
                self.fail("unexpected target")
        self.path.write_text("keep")
        with self.assertRaises(FileExistsError), watch(self.path, 6379):
            self.fail("unexpected overwrite")
        self.assertEqual(self.path.read_text(), "keep")


def live():
    with tempfile.TemporaryDirectory() as temp, socket.create_server(("127.0.0.1", 0)) as listener:
        address = listener.getsockname()
        target = Path(temp)/"watch.csv"
        with socket.create_connection(address, timeout=3) as client, listener.accept()[0] as server:
            origin = client.getsockname()[1]
            try:
                with watch(target.with_name("abort.csv"), address[1]):
                    raise InterruptedError()
            except InterruptedError:
                pass
            with watch(target, address[1]):
                start = time.time_ns()
                time.sleep(.25)
                server.sendall(b"+PONG\r\n")
                middle = time.time_ns()
                time.sleep(.25)
                end = time.time_ns()
                if client.recv(7, socket.MSG_WAITALL) != b"+PONG\r\n":
                    raise RuntimeError("lost response")
        trace, stats = read(target, start, end)
        before = overlap(trace, start, middle, origin)
        after = overlap(trace, middle, end, origin)
        if before["rx"] != 0 or after["rx"] != 7:
            raise RuntimeError(f"queue calibration failed {before} {after}")
        print("M48 known unread reply verified", stats)


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--live", action="store_true")
    args = parser.parse_args()
    if not unittest.main(argv=["watch"], exit=False, verbosity=2).result.wasSuccessful():
        raise SystemExit(1)
    if args.live:
        live()
