"""Offline M51 evidence checks. --live uses private Unix and loopback TCP sockets."""
import argparse
from array import array
import csv
import fcntl
import os
from pathlib import Path
import socket
import struct
import subprocess
import sys
import tempfile
import time
import unittest

import m51_observer as obs

PONG = b"+PONG\r\n"
HOST = "127.0.0.1"


class Replay(unittest.TestCase):
    def setUp(self):
        self.root = Path(self.enterContext(tempfile.TemporaryDirectory()))
        # A reordered registration, an unsampled short lifetime and a reused port.
        self.lives = [
            ["detail", 23, 2, 4444, 3000, 1300, 300, 1350, 350, 1, 1],
            ["detail", 23, 1, 4444, 3000, 1500, 500, 5002000, 5001000, 1, 2],
            ["stock", 31, 1, 4444, 3000, 6002000, 6001000, 10002000, 10001000, 2, 3],
        ]
        self.frames = [
            [0, 1100, 100, 30, 30, 0, 100, 0, "begin"],
            [1, 4001200, 4000200, 30, 30, 100, 500, 1, "D1:0:7"],
            [2, 8001400, 8000400, 30, 30, 300, 700, 1, ""],
            [3, 11001100, 11000100, 30, 30, 0, 1000, 0, "end"],
        ]

    def read(self):
        for name, header, rows in (("observer.csv", obs.COLUMNS, self.frames),
                                   ("lifecycle.csv", obs.LIFECYCLE, self.lives)):
            with (self.root/name).open("w", newline="") as stream:
                csv.writer(stream, lineterminator="\n").writerows([header, *rows])
        return obs.read(self.root)

    def test_intervals(self):
        trace, lives, stats = self.read()
        self.assertEqual(len(lives), 3)
        self.assertEqual(stats["cpu_ns"], 900)
        self.assertEqual(stats["peak_active"], 1)
        self.assertEqual(stats["missed"], 0)
        self.assertEqual(stats["max_clock_ns"], 0)
        self.assertEqual(obs.inside(trace, 4001200, 4001230, "detail", 1),
                         [(4001200, 4001230, 0, 7)])
        self.assertFalse(obs.inside(trace, 4001201, 5000000, "detail", 1))
        self.assertFalse(obs.inside(trace, 3000000, 4001229, "detail", 1))
        self.assertFalse(obs.inside(trace, 2000, 10000000, "detail", 2))
        self.assertEqual(trace[2][2], {("stock", 1): (0, 0)})

    def test_clock_range(self):
        self.frames[1][1] -= 100
        self.frames[2][1] += 300
        self.assertEqual(self.read()[2]["max_clock_ns"], 400)

    def test_reject_corruption(self):
        for row, i, bad in [
                (self.lives[0], 1, 22), (self.lives[0], 2, 3), (self.lives[0], 2, 1),
                (self.lives[0], 3, 65536), (self.lives[0], 7, 1700),
                (self.lives[1], 9, 2), (self.lives[1], 8, 4000210),
                (self.lives[2], 1, 23), (self.lives[2], 10, 4),
                (self.frames[1], 0, 2), (self.frames[1], 6, 50), (self.frames[1], 5, 50),
                (self.frames[1], 7, 2), (self.frames[1], 8, "D1:0:7|D1:1:2"),
                (self.frames[1], 8, "D1:0:0"), (self.frames[1], 8, "D1:0:-1"),
                (self.frames[2], 8, "D1:0:7"), (self.frames[3], 8, "")]:
            with self.subTest(entry=row, field=i, mutation=bad):
                previous, row[i] = row[i], bad
                with self.assertRaises(ValueError):
                    self.read()
                row[i] = previous


def connect(path):
    channel = socket.socket(socket.AF_UNIX, socket.SOCK_SEQPACKET)
    channel.settimeout(3)
    channel.connect(path)
    return channel


def request(client, gen, arm="detail"):
    port = client.getsockname()[1]
    peer = client.getpeername()[1]
    return f"open {arm} {os.getpid()} {gen} {port} {peer}".encode()


def send(channel, data, *clients):
    fds = array("i", [s.fileno() for s in clients])
    channel.sendmsg([data], [(socket.SOL_SOCKET, socket.SCM_RIGHTS, fds)])


def unregister(channel):
    channel.sendall(b"close")
    if channel.recv(16) != b"ok":
        raise RuntimeError("missing close acknowledgement")


def peer(path, fd, arm):
    # A second process proves that SO_PEERCRED is per registration.
    with socket.socket(fileno=fd) as client, connect(path) as channel:
        send(channel, request(client, 1, arm), client)
        if channel.recv(16) != b"ok":
            raise RuntimeError("open was not acknowledged")
        print("ready", flush=True)
        if sys.stdin.readline() == "close\n":
            unregister(channel)
        else:
            os._exit(2)


def fd_count(pid):
    return len(os.listdir(f"/proc/{pid}/fd"))


class Loopback(unittest.TestCase):
    def setUp(self):
        self.root = Path(self.enterContext(tempfile.TemporaryDirectory()))
        self.listener = self.enterContext(socket.create_server((HOST, 0)))
        self.listener.settimeout(3)

    def pair(self, port=0):
        client = self.enterContext(socket.socket())
        client.setsockopt(socket.SOL_SOCKET, socket.SO_REUSEADDR, 1)
        client.settimeout(3)
        client.bind((HOST, port))
        client.connect(self.listener.getsockname())
        server, _ = self.listener.accept()
        server.settimeout(3)
        return client, self.enterContext(server)

    def register(self, observer, client, gen=1):
        channel = self.enterContext(connect(observer.path))
        send(channel, request(client, gen), client)
        self.assertEqual(channel.recv(16), b"ok")
        return channel

    def other(self, observer, client):
        cmd = [sys.executable, "-B", __file__, "--peer", observer.path, str(client.fileno())]
        proc = subprocess.Popen(cmd, pass_fds=(client.fileno(),), text=True,
                                stdin=subprocess.PIPE, stdout=subprocess.PIPE)
        self.enterContext(proc)
        self.addCleanup(lambda: proc.kill() if proc.poll() is None else None)
        self.assertEqual(proc.stdout.readline(), "ready\n")
        return proc

    def test_swap_and_release(self):
        first, second = self.pair(), self.pair()
        flags = [fcntl.fcntl(c, fcntl.F_GETFL) for c, _ in (first, second)]
        parent = fd_count("self")
        windows = []
        with obs.watch(self.root) as observer:
            self.assertTrue(os.path.isabs(observer.path))
            self.assertEqual(os.stat(Path(observer.path).parent).st_mode & 0o777, 0o700)
            pid = observer.proc.pid
            initial = fd_count(pid)
            channel = self.register(observer, first[0])
            other = self.other(observer, second[0])
            self.assertEqual(fd_count(pid), initial+4)
            for client, server in (first, second):
                server.sendall(PONG)
                self.assertEqual(client.recv(7, socket.MSG_PEEK), PONG)
                start = time.time_ns()
                time.sleep(.12)
                windows.append((start, time.time_ns()))
                self.assertEqual(client.recv(7), PONG)
            observer.check()
            other.stdin.write("close\n")
            other.stdin.flush()
            self.assertEqual(other.wait(timeout=3), 0)
            other.stdin.close()
            other.stdout.close()
            unregister(channel)
            self.assertEqual(channel.recv(16), b"")
            channel.close()
            self.assertEqual(fd_count(pid), initial)
            for i, (client, server) in enumerate((first, second)):
                self.assertEqual(fcntl.fcntl(client, fcntl.F_GETFL), flags[i])
                client.sendall(b"still live")
                self.assertEqual(server.recv(10), b"still live")
        self.assertEqual(fd_count("self"), parent)
        self.assertFalse(Path(observer.path).exists())
        trace, lives, stats = obs.read(self.root)
        self.assertEqual(stats["peak_active"], 2)
        self.assertEqual(lives["stock", 1]["pid"], other.pid)
        for i, arm in enumerate(("detail", "stock")):
            life = lives[arm, 1]
            self.assertLessEqual(life["open_ns"], windows[0][0])
            self.assertGreaterEqual(life["close_ns"], windows[1][1])
            for j, (start, stop) in enumerate(windows):
                values = {rx for _, _, _, rx in obs.inside(trace, start, stop, arm, 1)}
                self.assertEqual(values, {7 if i == j else 0})
        with self.assertRaises(FileExistsError), obs.watch(self.root):
            self.fail("existing evidence overwritten")

    def test_reuse_and_duplicate_close(self):
        with obs.watch(self.root) as observer:
            client, server = self.pair()
            port = client.getsockname()[1]
            old = self.register(observer, client, 2)
            server.sendall(PONG)
            self.assertEqual(client.recv(7, socket.MSG_PEEK), PONG)
            queued = time.time_ns()
            time.sleep(.08)
            # Force a reset in the test server to avoid TIME_WAIT on this tuple.
            server.setsockopt(socket.SOL_SOCKET, socket.SO_LINGER, struct.pack("ii", 1, 0))
            stop = time.time_ns()
            server.close()
            unregister(old)
            self.assertEqual(old.recv(16), b"")
            client.close()
            new, target = self.pair(port)
            current = self.register(observer, new, 1)
            with self.assertRaises(OSError):
                old.sendall(b"close")
            time.sleep(.08)
            unregister(current)
            new.close()
            self.assertEqual(target.recv(1), b"")
        trace, lives, _ = obs.read(self.root)
        for gen, value in ((2, 7), (1, 0)):
            window = lives["detail", gen]
            self.assertEqual(window["port"], port)
            a, b = (queued, stop) if gen == 2 else (window["open_ns"], window["close_ns"])
            samples = obs.inside(trace, a, b, "detail", gen)
            self.assertEqual({rx for _, _, _, rx in samples}, {value})

    def test_client_death(self):
        client, server = self.pair()
        with self.assertRaises(RuntimeError), obs.watch(self.root) as observer:
            child = self.other(observer, client)
            client.close()
            child.stdin.close()
            self.assertEqual(child.wait(timeout=3), 2)
            self.assertEqual(server.recv(1), b"")
            observer.proc.wait(timeout=3)
            observer.check()
        with self.assertRaises(ValueError):
            obs.read(self.root)

    def test_observer_death(self):
        client, server = self.pair()
        with self.assertRaises(RuntimeError), obs.watch(self.root) as observer:
            channel = self.register(observer, client)
            observer.proc.kill()
            observer.proc.wait(timeout=3)
            self.assertEqual(channel.recv(16), b"")
            server.sendall(PONG)
            self.assertEqual(client.recv(7), PONG)
            client.close()
            self.assertEqual(server.recv(1), b"")
            observer.check()

    def test_cancel(self):
        client, server = self.pair()
        with self.assertRaises(InterruptedError), obs.watch(self.root) as observer:
            self.register(observer, client)
            raise InterruptedError()
        self.assertIsNotNone(observer.proc.poll())
        client.close()
        self.assertEqual(server.recv(1), b"")

    def test_registration_timeout(self):
        with self.assertRaisesRegex(RuntimeError, "registration timeout"), obs.watch(self.root) as observer:
            channel = self.enterContext(connect(observer.path))
            observer.proc.wait(timeout=8)
            self.assertEqual(channel.recv(16), b"")
            observer.check()

    def test_application_failure_marker(self):
        with self.assertRaisesRegex(RuntimeError, "application handoff"), obs.watch(self.root) as observer:
            Path(observer.path+".error").write_text("failed")

    def test_invalid_packets(self):
        for n, issue in enumerate(("pid", "port", "peer", "duplicate", "two_fds", "udp", "leak", "gap")):
            with self.subTest(issue=issue):
                folder = self.root/str(n)
                folder.mkdir()
                client, server = self.pair()
                with self.assertRaises(RuntimeError), obs.watch(folder) as observer:
                    if issue in ("leak", "gap"):
                        channel = self.register(observer, client, 2 if issue == "gap" else 1)
                        if issue == "gap":
                            unregister(channel)
                        continue
                    if issue == "duplicate":
                        self.register(observer, client)
                    channel = self.enterContext(connect(observer.path))
                    words = request(client, 1).split()
                    if issue in ("pid", "port", "peer"):
                        words[dict(pid=2, port=4, peer=5)[issue]] = b"1"
                    fds = [client, client] if issue == "two_fds" else [client]
                    if issue == "udp":
                        fds = [self.enterContext(socket.socket(socket.AF_INET, socket.SOCK_DGRAM))]
                    send(channel, b" ".join(words), *fds)
                    self.assertNotEqual(channel.recv(16), b"ok")
                client.close()
                self.assertEqual(server.recv(1), b"")


if __name__ == "__main__":
    if sys.argv[1:2] == ["--peer"]:
        peer(sys.argv[2], int(sys.argv[3]), "stock")
    else:
        parser = argparse.ArgumentParser(description=__doc__)
        parser.add_argument("--live", action="store_true")
        args = parser.parse_args()
        unittest.main(argv=["observer"], defaultTest=["Replay", "Loopback"] if args.live else ["Replay"])
