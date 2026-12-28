"""M50 workload controls with simulated time, sockets and disk operations."""
import csv
from io import StringIO
from pathlib import Path
import tempfile
import unittest
from unittest.mock import MagicMock, Mock, patch

import m50_load as load


class Workload(unittest.TestCase):
    def test_absolute_slots(self):
        anchor = 5_000_000_000
        now = anchor - 100_000_000
        stream = StringIO()

        def sleep(seconds):
            nonlocal now
            now += round(seconds*1e9)

        def action(seq):
            nonlocal now
            now += 24_000_000 if seq == 0 else 1_000_000
            return 7

        with patch.object(load.time, 'monotonic_ns', side_effect=lambda: now), \
                patch.object(load.time, 'sleep', side_effect=sleep):
            load.record(stream, anchor, 50, 10, action)
        self.assertEqual(stream.getvalue().splitlines()[0], 'seq,scheduled_ns,start_ns,end_ns,result')
        rows = list(csv.DictReader(StringIO(stream.getvalue())))
        self.assertEqual([int(r['seq']) for r in rows], [0, 3, 4])
        for row in rows:
            n, planned, start, end, result = map(int, row.values())
            self.assertEqual((planned, start, result), (anchor+n*10_000_000, planned, 7))
            self.assertGreater(end, start)

    def test_expired_grid(self):
        stream = StringIO()
        action = Mock(return_value=7)
        with patch.object(load.time, "monotonic_ns", return_value=72_000_000), \
                self.assertRaises(RuntimeError):
            load.record(stream, 1_000_000, 50, 10, action)
        action.assert_not_called()

    def test_pong(self):
        client = Mock()
        client.recv.side_effect = [b"+PO", b"NG\r\n"]
        self.assertEqual(load.ping(client), 7)
        client.sendall.assert_called_once_with(b"*1\r\n$4\r\nPING\r\n")
        for bad in ([b"+PONG", b""], [b"+FAIL\r\n"]):
            client.recv.side_effect = bad
            with self.assertRaises(RuntimeError):
                load.ping(client)

    def test_sync(self):
        with patch.object(load.os, 'pwrite', return_value=4096) as write, \
                patch.object(load.os, 'fdatasync') as sync:
            for seq in (-1, 0, 8):
                self.assertEqual(load.write_sync(7, seq), 4096)
            blocks = set()
            for call in write.call_args_list:
                fd, data, offset = call.args
                self.assertEqual((fd, len(data), offset), (7, 4096, 0))
                blocks.add(data)
            self.assertEqual(len(blocks), 3)
            write.return_value = 4095
            with self.assertRaises(RuntimeError):
                load.write_sync(7, 9)
            self.assertEqual(sync.call_count, 3)

    def setUp(self):
        temp = tempfile.TemporaryDirectory(dir="/dev/shm")
        self.addCleanup(temp.cleanup)
        self.root = Path(temp.name)

    def test_arguments_and_collision(self):
        for args in ((True, 10, False), (65536, 10, False), (6380, False, True),
                     (6380, 0, False), (6380, 10, 1)):
            with self.assertRaises(ValueError), load.workload(self.root, *args):
                self.fail("invalid parameters")
        marker = self.root/"sync.csv"
        marker.write_text("keep")
        with self.assertRaises(FileExistsError), load.workload(self.root, 6380, 20, True):
            self.fail("overwrote prior data")
        self.assertEqual(marker.read_text(), "keep")
        self.assertEqual(list(self.root.iterdir()), [marker])


    def processes(self, *codes):
        procs = []
        for i, code in enumerate(codes):
            p = MagicMock()
            p.__enter__.return_value = p
            p.stdout.readline.side_effect = [b"ready 43001\n" if not i else b"ready\n", b"done 1\n"]
            p.wait.return_value = p.poll.return_value = code
            procs.append(p)
        self.enterContext(patch.object(load.select, "select", return_value=([1], [], [])))
        self.enterContext(patch.object(load.subprocess, "Popen", side_effect=procs))
        return procs

    def test_send_anchor_and_wait(self):
        procs = self.processes(0, 0)
        with load.workload(self.root, 6380, 20, True) as (start, report):
            self.assertEqual(report["ping_port"], 43001)
            for p in procs:
                p.stdout.readline.assert_called_once()
            start(99)
            with self.assertRaises(ValueError):
                start(100)
        for p in procs:
            p.stdin.write.assert_called_once_with(b"99\n")
            p.wait.assert_called_once()
            p.kill.assert_not_called()
        self.assertEqual(report, {"ping_port": 43001, "ping_count": 1, "sync_count": 1})
        self.assertEqual({p.name for p in self.root.iterdir()}, {"ping.csv", "sync.csv"})

    def test_failure_propagates(self):
        self.processes(1)
        with self.assertRaises(RuntimeError), load.workload(self.root, 6380, 20, False) as (start, _):
            start(99)
        self.assertFalse((self.root / "sync.csv").exists())

    def test_missing_port(self):
        proc, = self.processes(0)
        proc.stdout.readline.side_effect = [b"ready\n"]
        with self.assertRaises(RuntimeError), load.workload(self.root, 6380, 20, False):
            self.fail("worker did not identify the reference client")

    def test_missing_count(self):
        proc, = self.processes(0)
        proc.stdout.readline.side_effect = [b"ready 43001\n", b""]
        with self.assertRaises(RuntimeError), load.workload(self.root, 6380, 20, False) as (start, _):
            start(99)

    def test_abort_before_start(self):
        procs = self.processes(None, None)
        with self.assertRaises(InterruptedError), load.workload(self.root, 6380, 20, True):
            raise InterruptedError()
        for p in procs:
            p.kill.assert_called_once()
            p.wait.assert_called_once()


if __name__ == '__main__':
    unittest.main(verbosity=2)
