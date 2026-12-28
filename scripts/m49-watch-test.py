"""Offline framing tests and --live checks on private IPv4 loopback pairs."""
import argparse
from contextlib import ExitStack
import csv
import fcntl
from functools import partial
from pathlib import Path
import runpy
import socket
import struct
import tempfile
import time
import unittest

import m48_watch
import m49_watch as observer


class Frames(unittest.TestCase):
    def test_batch_grid(self):
        start = 120000003
        points = (18, 28, 38, 48, 58, 68, 78, 88, 98, 108, 118, 148, 198, 298, 398)
        self.assertEqual(observer.OFFSETS, tuple(ms*10**6 for ms in points))
        for elapsed, expected in ((-1, 18), (0, 18), (17, 18), (18, 28), (77, 78),
                                  (118, 148), (148, 198), (198, 298), (398, 518),
                                  (499, 518), (500, 518), (518, 528), (1222, 1298),
                                  (60000, 60018)):
            self.assertEqual(observer.next_scan(start, start+elapsed*10**6), start+expected*10**6)

    def test_initial_batch_grid(self):
        start = 120000003
        for elapsed, expected in ((-1, 0), (0, 8), (7, 8), (120, 128), (152, 160), (159, 160),
                                  (160, 210), (209, 210), (456, 460), (460, 500), (499, 500),
                                  (500, 508), (1201, 1210), (60000, 60008)):
            self.assertEqual(observer.next_scan(start, start+elapsed*10**6, initial=True),
                             start+expected*10**6)
        self.assertEqual(len(observer.INITIAL_OFFSETS), 27)
        self.assertEqual(observer.INITIAL_OFFSETS[-1], 460000000)

    def test_local_filter_and_duplicate(self):
        with tempfile.TemporaryDirectory() as temp:
            path = Path(temp)/"tcp"
            line = "0: 0100007F:AD00 0100007F:ABCD 01 0000000A:000000FA\n"
            path.write_text("sl local_address rem_address st tx_queue rx_queue\n"+line+
                            line.replace("ABCD", "ABCE")+line.replace(" 01 ", " 06 "))
            self.assertEqual(observer.local(path, 0xABCD), {0xAD00: (10, 250)})
            with path.open("a") as stream:
                stream.write(line)
            self.assertIsNone(observer.local(path, 0xABCD))

    def test_replay_and_absence(self):
        with tempfile.TemporaryDirectory() as temp:
            path = Path(temp)/"queue.csv"
            with path.open("w", newline="") as stream:
                out = csv.writer(stream)
                out.writerow(m48_watch.COLUMNS)
                out.writerows([
                    [0, 100, 5, 0, 2, 0, 0, 0, 0, 0, 0, 0],
                    [1, 120, 5, 0, 3, 1, 1, 0, 0, 0, 0, 0],
                    [1, 0, 0, 0, 0, 0, 0, 123, 1, 0, 8, 0],
                    [2, 140, 5, 0, 4, 0, 0, 0, 0, 0, 0, 1],
                    [3, 160, 5, 0, 5, 1, 0, 0, 0, 0, 0, 0],
                    [4, 180, 5, 0, 6, 0, 1, 0, 0, 0, 0, 0],
                    [4, 0, 0, 0, 0, 0, 0, 123, 0, 0, 0, 0],
                    [5, 200, 5, 0, 7, 0, 0, 0, 0, 0, 0, 0]])
            old = m48_watch.read(path, 110, 190)
            trace, stats = observer.read(path, 110, 190)
            self.assertEqual((trace, stats), old)
            self.assertEqual(observer.coverage(trace, 110, 190, 123), dict(valid=2, ambiguous=1, missing=1))
            self.assertEqual(observer.coverage(trace, 121, 162, 123), dict(valid=0, ambiguous=1, missing=0))
            self.assertEqual(observer.coverage(trace, 150, 154, 123), dict(valid=0, ambiguous=0, missing=0))
            self.assertIsNone(observer.overlap(trace, 136, 156, 123)["rx"])
            self.assertEqual(observer.overlap(trace, 160, 166, 123)["rx"], 8)
            with self.assertRaises(FileExistsError), observer.watch(path, 6380):
                self.fail("overwrote evidence")
            with path.open("a") as stream:
                stream.write("truncated\n")
            with self.assertRaises(ValueError):
                observer.read(path, 110, 190)

    def test_invalid_port(self):
        with tempfile.TemporaryDirectory() as temp:
            path = Path(temp)/"watch.csv"
            for port in (0, -1, 65536, True):
                with self.assertRaises(ValueError), observer.watch(path, port):
                    self.fail("invalid target")
            with self.assertRaises(ValueError), observer.watch(path, 6380, initial="false"):
                self.fail("invalid schedule")
            self.assertFalse(path.exists())


def pending(client):
    # Linux TIOCOUTQ on this test's own sender. The peer never drains it.
    return struct.unpack("=i", fcntl.ioctl(client, 0x5411, bytes(4)))[0]


def live():
    with ExitStack() as stack:
        folder = Path(stack.enter_context(tempfile.TemporaryDirectory()))
        listener = stack.enter_context(socket.create_server(("127.0.0.1", 0)))
        listener.setsockopt(socket.SOL_SOCKET, socket.SO_RCVBUF, 4096)
        addr = listener.getsockname()

        def pair():
            client = stack.enter_context(socket.create_connection(addr, timeout=3))
            return client, stack.enter_context(listener.accept()[0])

        receiver, server = pair()
        sender, _ = pair()
        sender.setsockopt(socket.SOL_SOCKET, socket.SO_SNDBUF, 32768)
        sender.setblocking(False)
        sender.send(bytes(512*1024))
        time.sleep(.2)
        tx = pending(sender)
        if tx <= 0:
            raise RuntimeError("loopback fixture did not queue sender bytes")
        watch = runpy.run_path(str(Path(__file__).with_name("m49_watch.py")))["watch"]
        try:
            with watch(folder/"cancel.csv", addr[1]):
                raise InterruptedError()
        except InterruptedError:
            pass

        # Interleave identical private loopback checks. Report actual CPU
        # and timing, without using this short run as a load acceptance gate.
        samplers = (("M48", m48_watch.watch), ("M49-initial", partial(watch, initial=True)), ("M49", watch))
        for index, (name, sampler) in enumerate(samplers + samplers[::-1]):
            path = folder/f"window-{index}.csv"
            with sampler(path, addr[1]) as control:
                start = time.time_ns()
                if control is not None:
                    control.align(time.monotonic_ns())
                time.sleep(.22)
                before = time.time_ns()
                server.sendall(b"+PONG\r\n")
                sent = time.time_ns()
                time.sleep(.37)
                queued = time.time_ns()
                if receiver.recv(7, socket.MSG_WAITALL) != b"+PONG\r\n":
                    raise RuntimeError("unexpected fixture reply")
                drained = time.time_ns()
                time.sleep(.42)
                end = time.time_ns()
            trace, stats = observer.read(path, start, end)
            if (trace, stats) != m48_watch.read(path, start, end):
                raise RuntimeError("incompatible evidence")
            port = receiver.getsockname()[1]
            rx = [observer.overlap(trace, a, b, port)["rx"]
                  for a, b in [(start, before), (sent, queued), (drained, end)]]
            measured = observer.overlap(trace, start, end, sender.getsockname()[1])
            if rx != [0, 7, 0] or measured["tx"] != tx or pending(sender) != tx:
                raise RuntimeError(f"queue mismatch {rx} {tx} {measured}")
            split = observer.coverage(trace, start, end, port)
            if sum(split.values()) != stats["inside"] or split["valid"] == 0:
                raise RuntimeError(f"coverage mismatch {split}")
            print(name, "rx", rx, "tx", tx,
                  "wall_ns", end-start, "coverage", split, "stats", stats)


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--live", action="store_true")
    args = parser.parse_args()
    if not unittest.main(argv=["watch"], exit=False, verbosity=2).result.wasSuccessful():
        raise SystemExit(1)
    if args.live:
        live()
