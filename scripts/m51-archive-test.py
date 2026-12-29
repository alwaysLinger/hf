"""Round-trip synthetic M51 trials, then corrupt one archive boundary at a time."""
import base64
import json
import lzma
from pathlib import Path
import runpy
import tempfile
import unittest
from unittest.mock import patch

import m47_archive as codec
import m51_archive as archive

fixture = runpy.run_path(str(Path(__file__).with_name("m49-archive-test.py")))["fixture"]
HEADER = b"seq,wall_ns,mono_ns,span_ns,mono_span_ns,late_ns,cpu_ns,active,changes\n"
FRAMES = (HEADER + b"0,100,90,1,1,0,2,0,begin\n1,101,91,1,1,0,3,2,D1:0:7|S2:0:0\n"
         b"2,102,92,1,1,0,4,2,\n3,103,93,1,1,0,5,2,D1:0:0\n4,104,94,1,1,0,6,0,end\n")


def example(raw, smoke=True, long=2):
    for load in ("quiet", "sync"):
        names = [f"k{i}" for i in range(3 if smoke else 9)]
        if load == "quiet":
            names.extend(f"r{i}" for i in range(long))
        for name in names:
            index = int(name[1:])
            calibration = name.startswith("k")
            profile = "ABCBCACAB"[index] if calibration else "C"
            start = 500+index if calibration else 100+index*10
            trial = fixture(raw/load, name, start, 1 if calibration else 2 if smoke else 6,
                            calibration or index % 2 == 0, False, "smoke" if smoke else "full")
            metadata = dict(base="a"*40, protocol="b"*64, sources={}, trial=name, load=load,
                            profile=profile, smoke=smoke, pids={}, peer=6379, windows=[])
            (trial/"m51.json").write_text(json.dumps(metadata)+"\n")
            if load == "sync":
                (trial/"sync.csv").write_bytes(b"seq,scheduled_ns,start_ns,end_ns,result\n0,1,2,3,4096\n")
            if profile == "C":
                (trial/"bindings.csv").write_text(f"id,gen\nc{start}-detail-0-pre12-000001-00,1\n")
                (trial/"lifecycle.csv").write_bytes(
                    b"arm,pid,gen,port,peer,open_ns,open_mono_ns,close_ns,close_mono_ns,first_seq,end_seq\n"
                    b"detail,1234,1,6001,6379,100,90,104,94,1,4\n")
                (trial/"observer.csv").write_bytes(FRAMES)


def snapshot(root):
    return {p.relative_to(root): p.read_bytes() for p in root.rglob("*") if p.is_file()}


class Archive(unittest.TestCase):
    def setUp(self):
        temp = tempfile.TemporaryDirectory()
        self.addCleanup(temp.cleanup)
        self.root = Path(temp.name)
        self.raw, self.data, self.restored = [self.root/name for name in ("raw", "data", "restored")]

    def failed(self, unpack=False):
        fn, src, dest = ((archive.unpack, self.data, self.restored) if unpack
                         else (archive.pack, self.raw, self.data))
        with self.assertRaises(ValueError):
            fn(src, dest)
        self.assertFalse(dest.exists())

    def test_round_trip(self):
        for smoke, long in ((True, 2), (False, 0), (False, 2), (False, 6)):
            with self.subTest(smoke=smoke, long=long), tempfile.TemporaryDirectory(dir=self.root) as work:
                raw, data, restored = [Path(work)/name for name in ("raw", "data", "restored")]
                example(raw, smoke, long)
                with patch.object(archive, "FRAME_ROWS", 2):
                    archive.pack(raw, data)
                self.assertEqual(len(list((data/"quiet/k2").glob("observer-*.xz.b64"))), 3)
                self.assertTrue(all(f.stat().st_size < 50 << 20 for f in data.rglob("*.b64")))
                archive.unpack(data, restored)
                self.assertEqual(snapshot(raw), snapshot(restored))
                for src, dst, fn in ((raw, data, archive.pack), (data, restored, archive.unpack)):
                    with self.assertRaises(ValueError):
                        fn(src, dst)
                self.assertEqual(snapshot(raw), snapshot(restored))

    def test_unsafe_input(self):
        example(self.raw)
        trial = self.raw/"quiet/k2"
        for name, data in [
            ("observer.csv", None), ("observer.csv", FRAMES[:-2]),
            ("observer.csv", FRAMES.replace(b"D1:0:7", b"secret")),
            ("bindings.csv", b"id,gen\ntoken,2\n"), ("lifecycle.csv", b"wrong\n1\n"),
            ("m51.json", b'{"trial":"k2","token":"example"}'),
            ("m51.json", (trial/"m51.json").read_bytes().replace(b"quiet", b"sync")),
            ("clocks.json", b'{"reference":502,"anchors":{"../c502":{}}}'),
            ("c502/pre12-watch.csv", b"header\n"), ("extra", b"stale"),
            ("../k0/observer.csv", FRAMES), ("../../sync/k0/sync.csv", None),
        ]:
            with self.subTest(name=name):
                path = trial/name
                old = path.read_bytes() if path.exists() else None
                if data is None:
                    path.unlink()
                else:
                    path.write_bytes(data)
                self.failed()
                if old is None:
                    path.unlink()
                else:
                    path.write_bytes(old)
        with patch.object(archive, "OBSERVER_LIMIT", 32):
            self.failed()
        with patch.object(archive, "MAX_FRAMES", 4):
            self.failed()
        with self.assertRaises(ValueError):
            archive.pack(self.raw, trial/"nested")
        path = trial/"observer.csv"
        target = self.root/"outside"
        path.rename(target)
        path.symlink_to(target)
        self.failed()
        path.unlink()
        path.hardlink_to(target)
        self.failed()
        self.assertEqual(target.read_bytes(), FRAMES)

    def test_manifest_and_volume_validation(self):
        example(self.raw)
        with patch.object(archive, "FRAME_ROWS", 2):
            archive.pack(self.raw, self.data)
        parts = self.data/"quiet/k2"
        first, second, last = sorted(parts.glob("observer-*.xz.b64"))
        index = self.data/"manifest.json"
        for path, replacement in [
            (index, None), (index, b"{}\n"), (last, None),
            (second, first.read_bytes()), (first, first.read_bytes()[:-9]),
            (parts/"extra.xz.b64", first.read_bytes()),
            (parts/"core.xz.b64", (self.data/"sync/k2/core.xz.b64").read_bytes()),
        ]:
            with self.subTest(path=path):
                old = path.read_bytes() if path.exists() else None
                if replacement is None:
                    path.unlink()
                else:
                    path.write_bytes(replacement)
                self.failed(unpack=True)
                if old is None:
                    path.unlink()
                else:
                    path.write_bytes(old)
        with patch.object(archive, "VOLUME_LIMIT", 32):
            self.failed(unpack=True)
        with patch.object(archive, "OBSERVER_LIMIT", 32):
            self.failed(unpack=True)
        with patch.object(archive, "MAX_FRAMES", 4):
            self.failed(unpack=True)
        original = first.read_bytes()
        frame = lzma.decompress(base64.b64decode(original))
        header, payload = frame.split(b"\n", 1)
        for bad in ("../escape", "/escape", "other.csv"):
            manifest = json.loads(header)
            manifest[2][0][0] = bad
            first.write_bytes(codec.armor(lzma.compress(json.dumps(manifest).encode()+b"\n"+payload)))
            self.failed(unpack=True)
        first.write_bytes(original)
        first.rename(self.root/"outside")
        first.symlink_to(self.root/"outside")
        self.failed(unpack=True)
        self.assertEqual((self.root/"outside").read_bytes(), original)


if __name__ == "__main__":
    unittest.main()
