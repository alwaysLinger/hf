"""Exercise M47 and M48 evidence transport without starting a benchmark."""
import base64
from hashlib import sha256
import lzma
from pathlib import Path
import tempfile
import unittest
from unittest.mock import patch

import m47_archive as archive
from m48_watch import COLUMNS

WATCH = ",".join(COLUMNS).encode() + b"\n"


def files(root):
    return {p.relative_to(root): p.read_bytes() for p in root.glob("*/*")}


class Archive(unittest.TestCase):
    def setUp(self):
        temp = tempfile.TemporaryDirectory()
        self.addCleanup(temp.cleanup)
        self.root = Path(temp.name)
        self.source = self.root / "input"
        self.volumes = self.root / "volumes"
        self.output = self.root / "output"
        self.trial = self.source / "r0"
        self.trial.mkdir(parents=True)
        (self.trial / "events.csv").write_bytes(
            b"id,start_ns,value\nc0-stock-0-pre12-000000-00,1798419504612813585,9\nc0-detail-0-post12-000001-11,1798419504612813573,8\n")
        (self.trial / "samples.csv").write_bytes(b"id,seq\r\n")
        (self.trial / "run.json").write_bytes(b'{ "mode": "smoke" }\n')

    def test_lossless(self):
        short = self.source / "k3"
        short.mkdir()
        (short / "latency.csv").write_bytes(
            b"id,delay_ns,code\r\n001,0,200\r\n002,3000000,503\r\n")
        self.volumes.mkdir()
        archive.pack(self.source, self.volumes)
        self.assertEqual(sorted(p.name for p in self.volumes.iterdir()), ["k3.xz.b64", "r0.xz.b64"])
        self.output.mkdir()
        archive.unpack(self.volumes, self.output)
        self.assertEqual(files(self.source), files(self.output))
        again = self.root / "again"
        archive.pack(self.output, again)
        for path in self.volumes.iterdir():
            self.assertEqual(path.read_bytes(), (again / path.name).read_bytes())
            self.assertTrue(all(0 < len(line) <= 128 for line in path.read_text("ascii").splitlines()))

    def test_bad_input(self):
        for name, data in [
            ("private.json", b"{}"), ("events.csv", b"a,b\n9\n"), ("events.csv", b"a\n\x00\n"),
            ("run.json", b'{"token":"dummy"}'), ("run.json", b"\xff"), ("run.json", b"not-json"),
            ("events.csv", b"id,start_ns\ncustomer,2\n"), ("events.csv", b"id,token\n1,2\n"),
            ("samples.csv", b"id,seq\r\n1,2\n"), ("run.json", b'{"ledger":[{"secret":"dummy"}]}'),
            ("run.json", b'{"comment":"unexpected input"}'),
        ]:
            with self.subTest(name=name, data=data):
                path = self.trial / name
                old = path.read_bytes() if path.exists() else None
                path.write_bytes(data)
                with self.assertRaises(ValueError):
                    archive.pack(self.source, self.volumes)
                self.assertFalse(self.volumes.exists())
                if old is not None:
                    path.write_bytes(old)
                else:
                    path.unlink()

    def test_safe_paths(self):
        (self.source / "r1").symlink_to(self.trial)
        with self.assertRaises(ValueError):
            archive.pack(self.source, self.volumes)
        (self.source / "r1").unlink()
        link = self.trial / "stock.json"
        link.symlink_to(self.trial / "run.json")
        with self.assertRaises(ValueError):
            archive.pack(self.source, self.volumes)
        link.unlink()
        with self.assertRaises(ValueError):
            archive.pack(self.source, self.source / "sub")
        archive.pack(self.source, self.volumes)
        self.output.symlink_to(self.source)
        with self.assertRaises(ValueError):
            archive.unpack(self.volumes, self.output / "sub")
        with self.assertRaises(ValueError):
            archive.unpack(self.volumes, self.source)
        self.assertFalse((self.source / "sub").exists())
        (self.volumes / "k1.xz.b64").symlink_to(self.volumes / "r0.xz.b64")
        with self.assertRaises(ValueError):
            archive.unpack(self.volumes, self.root / "other")

    def test_damaged_volume(self):
        archive.pack(self.source, self.volumes)
        original = self.volumes / "r0.xz.b64"
        duplicate = self.volumes / "r1.xz.b64"
        duplicate.write_bytes(original.read_bytes())
        with self.assertRaises(ValueError):
            archive.unpack(self.volumes, self.output)
        self.assertFalse(self.output.exists())
        duplicate.unlink()
        raw = base64.b64decode(original.read_bytes())
        payload = lzma.decompress(raw)
        digest = sha256((self.trial / "run.json").read_bytes()).hexdigest().encode()
        self.assertIn(digest, payload)
        for data in [
            raw[:-1], raw + raw, lzma.compress(payload + b"junk"),
            lzma.compress(payload.replace(b'"delta"', b'"unknown"')),
            lzma.compress(payload.replace(b"c0-stock-0", b"other-data")),
            lzma.compress(payload.replace(digest, b"0" * 64)),
            lzma.compress(payload.replace(b"run.json", b"../escape")),
            lzma.compress(payload.replace(b"run.json", b"events.csv")),
        ]:
            original.write_bytes(archive.armor(data))
            with self.assertRaises(ValueError):
                archive.unpack(self.volumes, self.output)
            self.assertFalse(self.output.exists())
        original.write_bytes(b"!" + archive.armor(raw))
        with self.assertRaises(ValueError):
            archive.unpack(self.volumes, self.output)

    def test_budget(self):
        with patch.object(archive, "RAW_LIMIT", 32), self.assertRaises(ValueError):
            archive.pack(self.source, self.volumes)
        archive.pack(self.source, self.volumes)
        for key in ("RAW_LIMIT", "FRAME_LIMIT", "VOLUME_LIMIT"):
            with patch.object(archive, key, 32), self.assertRaises(ValueError):
                archive.unpack(self.volumes, self.output)
            self.assertFalse(self.output.exists())

    def test_warm_and_watch(self):
        (self.trial / "latency.csv").write_bytes(
            b"trial,window,tick\nc3-stock-0,warm,0\nc4-detail-0,warm,1\n")
        (self.trial / "events.csv").write_bytes(
            b"id,value\nc3-stock-0-warm-000001-01,4\nc4-detail-0-warm-000000-00,5\n")
        (self.trial / "warm.csv").write_bytes(b"source,value\nredis,1\n")
        (self.trial / "warm-queues.csv").write_bytes(b"port,count\n1234,1\n")
        for phase in ("pre12", "online", "post4", "post12", "warm"):
            (self.trial / (phase + "-watch.csv")).write_bytes(
                WATCH + b"0,1798419504612813585,15,0,100,1,1,0,0,0,0,0\n0,0,0,0,0,0,0,123,1,7,11,0\n")
        for prefix, n in (("k", 9), ("r", 12)):
            for i in range(n):
                path = self.source / (prefix + str(i))
                path.mkdir(exist_ok=True)
                (path / "stock.json").write_bytes(b"{}\n")
        archive.pack(self.source, self.volumes, m48=True)
        archive.unpack(self.volumes, self.output, m48=True)
        self.assertEqual(files(self.source), files(self.output))
        self.assertEqual(len(list(self.volumes.iterdir())), 21)

    def test_m48_separate_format(self):
        archive.pack(self.source, self.volumes)
        with self.assertRaises(ValueError):
            archive.unpack(self.volumes, self.output, m48=True)
        other = self.root / "m48"
        archive.pack(self.source, other, m48=True)
        with self.assertRaises(ValueError):
            archive.unpack(other, self.output)
        for name in ("k9", "r12", "r01", "k00"):
            bad = self.source / name
            self.trial.rename(bad)
            with self.subTest(name=name), self.assertRaises(ValueError):
                archive.pack(self.source, self.output, m48=True)
            bad.rename(self.trial)
        self.assertFalse(self.output.exists())

    def test_m48_invalid_files(self):
        for name, data in [
            ("offline-watch.csv", WATCH), ("warm-watch.csv", b"seq,value\n1,2\n"),
            ("warm-watch.csv", WATCH + b"0,1,2,3,4,0,0,0,0,0,0,redis\n"),
            ("warm-watch.csv", WATCH + b"0,1,2,3,4,0,0,0,0,0,0,-1\n"),
            ("warm-watch.csv", WATCH + b"0,1,2,3,4,0,0,0,0,0,0,9223372036854775808\n"),
            ("warm.csv", b"id\nc0-stock-0-warm-0000-00\n"),
            ("warm-queues.csv", b"token\n1\n"),
        ]:
            with self.subTest(name=name, data=data):
                path = self.trial / name
                path.write_bytes(data)
                with self.assertRaises(ValueError):
                    archive.pack(self.source, self.volumes, m48=True)
                self.assertFalse(self.volumes.exists())
                path.unlink()
        (self.trial / "events.csv").write_bytes(b"phase\nwarm\n")
        with self.assertRaises(ValueError):
            archive.pack(self.source, self.volumes)

    def test_m48_budget(self):
        layout = archive.Layout(True)
        self.assertEqual((layout.raw, layout.frame, layout.volume, layout.rows, layout.cells),
                         (48 << 20, 64 << 20, 12 << 20, 300_000, 4_000_000))
        archive.pack(self.source, self.volumes, m48=True)
        for key in ("raw", "frame", "volume", "rows", "cells"):
            with (self.subTest(key=key), patch.object(layout, key, 1),
                  patch.object(archive, "Layout", return_value=layout)):
                with self.assertRaises(ValueError):
                    archive.pack(self.source, self.output, m48=True)
                with self.assertRaises(ValueError):
                    archive.unpack(self.volumes, self.output, m48=True)
                self.assertFalse(self.output.exists())

    def test_m48_invalid_packed_numbers(self):
        # A damaged frame can contain individual negatives or running sums
        # outside the range of any valid original measurement.
        layout = archive.Layout(True)
        # Interleave the little-endian bytes of (2**63 - 1, 1).
        overflow = b"\xff\x01" + b"\xff\0" * 6 + b"\x7f\0"
        for kind, data in (("text", b"redis"), ("int", b"\xff" * 8), ("delta", overflow)):
            parts = [("header", WATCH), (kind, data)] + [("int", bytes(8))] * (len(COLUMNS)-1)
            with self.subTest(kind=kind), self.assertRaisesRegex(ValueError, "integer"):
                archive.restore(parts, layout, "pre12-watch.csv", layout.raw)


if __name__ == "__main__":
    unittest.main()
