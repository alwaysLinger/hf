"""Offline grid and input checks. --live also exercises a private TCP pair."""
import argparse
import fcntl
from pathlib import Path
import socket
import tempfile
import time
import unittest
from unittest.mock import Mock

import m49_watch
import m50_probe as probe


class Inputs(unittest.TestCase):
    def test_grid(self):
        anchor = 133742
        step = 4_000_000
        for offset, tick in ((-1, 0), (0, 1), (step-1, 1), (step, 2), (17*step+5, 18)):
            self.assertEqual(probe.next_scan(anchor, anchor+offset), anchor+tick*step)

    def test_reject_invalid_endpoints(self):
        with tempfile.TemporaryDirectory() as root:
            path = Path(root)/"frames.csv"
            for family, kind in ((socket.AF_INET6, socket.SOCK_STREAM), (socket.AF_INET, socket.SOCK_DGRAM)):
                client = Mock(spec=socket.socket, family=family, type=kind)
                with self.assertRaises(ValueError), probe.watch(path, client):
                    self.fail("invalid client accepted")
                self.assertFalse(path.exists())
            for local, peer in (("192.0.2.1", "127.0.0.1"), ("127.0.0.1", "192.0.2.1"),
                                ("127.0.0.1", None)):
                client = Mock(spec=socket.socket, family=socket.AF_INET, type=socket.SOCK_STREAM)
                client.getsockopt.return_value = socket.IPPROTO_TCP
                client.getsockname.return_value = (local, 43000)
                if peer is None:
                    client.getpeername.side_effect = OSError("unconnected")
                else:
                    client.getpeername.return_value = (peer, 6379)
                with self.assertRaises(ValueError), probe.watch(path, client):
                    self.fail("invalid endpoint accepted")
                self.assertFalse(path.exists())


class Loopback(unittest.TestCase):
    def setUp(self):
        temp = tempfile.TemporaryDirectory()
        self.addCleanup(temp.cleanup)
        self.path = Path(temp.name)/"frames.csv"
        with socket.create_server(("127.0.0.1", 0)) as listener:
            self.client = socket.create_connection(listener.getsockname(), timeout=5)
            self.addCleanup(self.client.close)
            self.server, _ = listener.accept()
            self.addCleanup(self.server.close)
        self.flags = fcntl.fcntl(self.client, fcntl.F_GETFL)

    def test_unread_and_drain(self):
        port = self.client.getsockname()[1]
        with probe.watch(self.path, self.client) as observer:
            start = time.time_ns()
            observer.align(time.monotonic_ns())
            with self.assertRaises(ValueError):
                observer.align(time.monotonic_ns())
            time.sleep(.2)
            sending = time.time_ns()
            self.server.sendall(b"+PONG\r\n")
            self.assertEqual(self.client.recv(7, socket.MSG_PEEK), b"+PONG\r\n")
            queued = time.time_ns()
            time.sleep(.2)
            reading = time.time_ns()
            self.assertEqual(self.client.recv(7), b"+PONG\r\n")
            drained = time.time_ns()
            time.sleep(.2)
            end = time.time_ns()
        self.assertEqual(observer.proc.poll(), 0)
        self.assertEqual(fcntl.fcntl(self.client, fcntl.F_GETFL), self.flags)
        trace, stats = m49_watch.read(self.path, start, end)
        self.assertGreater(stats["cpu_ns"], 0)
        self.assertTrue(all(list(clients) == [port] for _, _, _, clients in trace))
        for a, b, expected in ((start, sending, 0), (queued, reading, 7), (drained, end, 0)):
            self.assertEqual({clients[port][1] for x, y, _, clients in trace if a <= x and y <= b},
                             {expected})
        saved = self.path.read_bytes()
        with self.assertRaises(FileExistsError), probe.watch(self.path, self.client):
            self.fail("overwrote existing trace")
        self.assertEqual(saved, self.path.read_bytes())

    def test_cancel(self):
        with self.assertRaises(ValueError), probe.watch(self.path, self.client) as observer:
            pass
        self.assertEqual(observer.proc.poll(), 0)
        for aligned in (False, True):
            path = self.path.with_suffix(f".{aligned}")
            with self.assertRaises(InterruptedError), probe.watch(path, self.client) as observer:
                if aligned:
                    observer.align(time.monotonic_ns())
                raise InterruptedError()
            self.assertEqual(observer.proc.poll(), 0)
            self.assertEqual(fcntl.fcntl(self.client, fcntl.F_GETFL), self.flags)
            self.server.sendall(b"x")
            self.assertEqual(self.client.recv(1), b"x")


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--live", action="store_true")
    args = parser.parse_args()
    unittest.main(argv=["probe"], defaultTest=["Inputs", "Loopback"] if args.live else ["Inputs"], verbosity=2)
