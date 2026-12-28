"""Exercise the M47 evidence transport without starting a benchmark."""
import base64
from hashlib import sha256
import lzma
from pathlib import Path
import tempfile
import unittest
from unittest.mock import patch

import m47_archive as archive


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


if __name__ == "__main__":
    unittest.main()
