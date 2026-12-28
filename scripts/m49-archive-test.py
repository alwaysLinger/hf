"""Round-trip M49 evidence and reject incomplete, mixed or unsafe volumes offline."""
import json
from pathlib import Path
import tempfile
import unittest
from unittest.mock import patch

import m47_archive as previous
import m49_archive as archive


def files(root):
    return {p.relative_to(root): p.read_bytes() for p in root.rglob("*") if p.is_file()}


def fixture(root, name, start, count, online, watch, mode):
    trial = root / name
    trial.mkdir(parents=True)
    anchors = {}
    for n in range(start, start + count):
        cycle = trial / f"c{n}"
        cycle.mkdir()
        phases = ["pre12", "post4", "post12"] + (["online"] if online else [])
        anchors[cycle.name] = {phase: [[1, 2, 3], [4, 5, 6]] for phase in phases}
        for phase in phases:
            (cycle / (phase + ".csv")).write_bytes(b"target,seq\nredis,0\n")
            (cycle / (phase + "-queues.csv")).write_bytes(b"port,count\r\n1234,1\r\n")
            if watch:
                (cycle / (phase + "-watch.csv")).write_bytes(
                    previous.WATCH_HEADER + b"\n1,2,3,4,5,1,1,1234,1,0,7,0\n")
    (trial / "run.json").write_text(json.dumps({"mode": mode}))
    (trial / "clocks.json").write_text(json.dumps({"reference": start, "anchors": anchors}))
    for arm in ("stock", "detail"):
        (trial / (arm + ".json")).write_bytes(b'{"go":"go1.26.12"}\n')
    for metric in ("timeline", "events", "latency", "samples", "bursts"):
        (trial / (metric + ".csv")).write_text(f"id,tick\nc{start}-detail-0-pre12-000001-00,1\n")
    return trial


class Archive(unittest.TestCase):
    def setUp(self):
        temp = tempfile.TemporaryDirectory()
        self.addCleanup(temp.cleanup)
        self.root = Path(temp.name)
        self.source = self.root / "input"
        self.volumes = self.root / "volumes"
        self.output = self.root / "output"

    def round_trip(self, count):
        archive.pack(self.source, self.volumes)
        paths = list(self.volumes.iterdir())
        self.assertEqual(len(paths), count)
        self.assertTrue(all(p.stat().st_size < 50 << 20 for p in paths))
        archive.unpack(self.volumes, self.output)
        self.assertEqual(files(self.source), files(self.output))

    def test_full(self):
        trial = fixture(self.source, "r1", 110, 6, False, True, "full")
        record = b'{"mode":"full"}' + b" " * (1 << 20)
        (trial / "run.json").write_bytes(record)
        with self.assertRaises(ValueError):
            previous.validate("run.json", record)
        self.round_trip(10)

    def test_smoke(self):
        fixture(self.source, "k0", 300, 1, True, False, "smoke")
        fixture(self.source, "k2", 302, 1, True, True, "smoke")
        fixture(self.source, "r0", 100, 2, True, True, "smoke")
        fixture(self.source, "r1", 110, 2, False, True, "smoke")
        self.round_trip(22)

    def test_bad_input(self):
        trial = fixture(self.source, "k0", 300, 1, True, False, "smoke")
        for path, data in [
            (trial / "run.json", b'{"mode":"smoke","ledger":[{"token":"example"}]}'),
            (trial / "events.csv", b"id\nc99-stock-0\n"),
            (trial / "samples.csv", None),
            (trial / "c300/pre12-queues.csv", None),
            (trial / "c300/pre12-watch.csv", previous.WATCH_HEADER + b"\n"),
            (trial / "c300/other.csv", b"sample\n"),
            (trial / "clocks.json", b'{"reference":300,"anchors":{"../c300":{}}}'),
        ]:
            with self.subTest(path=path):
                old = path.read_bytes() if path.exists() else None
                if data is None:
                    path.unlink()
                else:
                    path.write_bytes(data)
                with self.assertRaises(ValueError):
                    archive.pack(self.source, self.volumes)
                self.assertFalse(self.volumes.exists())
                if old is None:
                    path.unlink()
                else:
                    path.write_bytes(old)

    def test_boundaries(self):
        trial = fixture(self.source, "k0", 300, 1, True, False, "smoke")
        with self.assertRaises(ValueError):
            archive.pack(self.source, self.source / "nested")
        (trial / "c300").rename(self.root / "elsewhere")
        (trial / "c300").symlink_to(self.root / "elsewhere")
        with self.assertRaises(ValueError):
            archive.pack(self.source, self.volumes)
        self.assertFalse(self.volumes.exists())

    def test_incomplete_and_mixed_volumes(self):
        trial = fixture(self.source, "r0", 100, 2, True, True, "smoke")
        archive.pack(self.source, self.volumes)
        path = self.volumes / "r0-c101.xz.b64"
        original = path.read_bytes()
        for replacement in (None, (self.volumes / "r0-c100.xz.b64").read_bytes(), original[:-7]):
            with self.subTest(size=len(replacement or b"")):
                if replacement is None:
                    path.unlink()
                else:
                    path.write_bytes(replacement)
                with self.assertRaises(ValueError):
                    archive.unpack(self.volumes, self.output)
                self.assertFalse(self.output.exists())
        path.write_bytes(original)
        with patch.object(archive, "VOLUME_LIMIT", 32), self.assertRaises(ValueError):
            archive.unpack(self.volumes, self.output)
        with self.assertRaises(ValueError):
            archive.unpack(self.volumes, self.source)
        self.assertFalse(self.output.exists())
        # Another run can have exactly the same filenames and cycle IDs.
        clocks = trial / "clocks.json"
        clocks.write_bytes(clocks.read_bytes().replace(b"[1, 2, 3]", b"[1, 3, 4]"))
        core = self.volumes / "r0-core.xz.b64"
        previous.encode(trial, core, archive.Layout("r0"), selected=True)
        with self.assertRaisesRegex(ValueError, "wrong volume"):
            archive.unpack(self.volumes, self.output)
        self.assertFalse(self.output.exists())


if __name__ == "__main__":
    unittest.main()
