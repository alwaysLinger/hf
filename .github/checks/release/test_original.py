"""Offline controls for a preserved Beta artifact. Never runs a downloaded binary."""
from hashlib import sha256
from io import BytesIO, StringIO
import json
from pathlib import Path
import tempfile
import unittest
from unittest.mock import patch
import zipfile

import original


class OriginalTest(unittest.TestCase):
    def setUp(self):
        # Synthetic fixtures must never appear as a successful real asset check in CI.
        output = patch("sys.stdout", StringIO())
        output.start()
        self.addCleanup(output.stop)
        self.lock = original.check()
        self.files = {"RELEASE.md": b"synthetic notes"}
        candidate = self.lock["candidate"]
        for name in candidate["checksums"]:
            self.files[name] = name.encode()
            candidate["checksums"][name] = sha256(self.files[name]).hexdigest()
        manifest = candidate | {"module": "example.org/archived"}
        self.files["candidate.json"] = (json.dumps(manifest, indent=2, sort_keys=True) + "\n").encode()
        self.lock["manifest_sha256"] = sha256(self.files["candidate.json"]).hexdigest()
        self.files["SHA256SUMS"] = "".join(
            f"{digest}  ./{name}\n" for name, digest in sorted(candidate["checksums"].items())).encode()
        notes = patch.object(original, "NOTES_SHA256", sha256(self.files["RELEASE.md"]).hexdigest())
        notes.start()
        self.addCleanup(notes.stop)

    def archive(self, **changes):
        data = BytesIO()
        with zipfile.ZipFile(data, "w") as archive:
            for name, contents in (self.files | changes).items():
                if contents is not None:
                    archive.writestr(name, contents)
        raw = data.getvalue()
        # Pin the synthetic ZIP so individual member checks can run independently.
        self.lock["zip_sha256"] = sha256(raw).hexdigest()
        return raw

    def test_pinned_history(self):
        candidate = self.lock["candidate"]
        notes = f"{candidate['commit']} example.org/archived/src/cmd/hf@{candidate['version']}\n".encode()
        with patch.object(original, "blob", return_value=b"module example.org/other\n"):
            with self.assertRaisesRegex(SystemExit, "original module"):
                original.original_module(self.lock)
        with patch.object(original, "blob", return_value=notes):
            with self.assertRaisesRegex(SystemExit, "private notes digest"):
                original.private_notes(self.lock)
        with patch.object(original, "blob", side_effect=[notes, b"module example.org/archived\n"]), \
                patch.object(original, "PRIVATE_NOTES_SHA256", sha256(notes).hexdigest()):
            self.assertEqual(original.private_notes(self.lock), notes.decode())

    def test_archive(self):
        with tempfile.TemporaryDirectory() as tmp:
            out = Path(tmp) / "verified"
            original.verify(self.archive(), self.lock, out)
            self.assertEqual({p.name: p.read_bytes() for p in out.iterdir()}, self.files)
            with self.assertRaises(FileExistsError):
                original.verify(self.archive(), self.lock, out)

    def test_preserved_zip_rejects_changed_lock_metadata(self):
        raw = self.archive()
        self.lock["candidate"]["commit"] = "0" * 40
        with self.assertRaisesRegex(SystemExit, "wrong candidate metadata"):
            original.verify(raw, self.lock)

    def test_preserved_zip_offline_read_only(self):
        raw = self.archive()
        with tempfile.TemporaryDirectory() as tmp:
            path = Path(tmp) / "original.zip"
            with patch("sys.argv", ["original.py", "--archive", str(path)]), \
                    patch.object(original, "check", return_value=self.lock), \
                    patch.object(original, "blob", side_effect=AssertionError("unexpected Git dependency")), \
                    patch.object(original, "api", side_effect=AssertionError("unexpected network access")):
                with self.assertRaisesRegex(SystemExit, "cannot read.*original.zip"):
                    original.main()
                self.assertFalse(path.exists())
                path.write_bytes(raw)
                original.main()
                self.assertEqual(path.read_bytes(), raw)
                # Change only the local header timestamp, leaving every payload intact.
                damaged = bytearray(raw)
                damaged[10] ^= 1
                path.write_bytes(damaged)
                with self.assertRaisesRegex(SystemExit, "artifact digest mismatch"):
                    original.main()
                self.assertEqual(path.read_bytes(), damaged)
                self.assertEqual(list(Path(tmp).iterdir()), [path])

    def test_reject_before_writing(self):
        wrong_version = self.lock["candidate"] | {"version": "v0.1.0-beta.2"}
        with tempfile.TemporaryDirectory() as tmp:
            out = Path(tmp) / "unverified"
            with self.assertRaisesRegex(SystemExit, "artifact digest mismatch"):
                original.verify(self.archive() + b"x", self.lock, out)
            for name, content, reason in (
                ("../bad", b"bad", "unexpected archive members"),
                ("candidate.json", None, "unexpected archive members"),
                ("candidate.json", b"{}", "wrong candidate"),
                ("candidate.json", json.dumps(wrong_version).encode(), "wrong candidate"),
                ("RELEASE.md", b"new notes", "original notes mismatch"),
                ("SHA256SUMS", b"", "wrong checksum list"),
            ):
                with self.subTest(member=name, content=content), self.assertRaisesRegex(SystemExit, reason):
                    original.verify(self.archive(**{name: content}), self.lock, out)
            for name in self.lock["candidate"]["checksums"]:
                data = self.files[name]
                changed = bytes([data[0] ^ 1]) + data[1:]
                with self.subTest(missing=name), self.assertRaisesRegex(SystemExit, "unexpected archive members"):
                    original.verify(self.archive(**{name: None}), self.lock, out)
                with self.subTest(altered=name), self.assertRaisesRegex(SystemExit, "wrong digest for " + name):
                    original.verify(self.archive(**{name: changed}), self.lock, out)
            self.assertFalse(out.exists())

    def test_reject_expired_or_unrelated_source(self):
        lock = self.lock
        sha = lock["candidate"]["commit"]
        run = dict(id=lock["run"], head_sha=sha, head_branch="main", event="push",
                   conclusion="success", head_repository=dict(full_name=original.REPO))
        item = dict(id=lock["artifact"], workflow_run=dict(id=run["id"]), expired=False,
                    name=f"hf-beta-candidate-{sha}-go1.27.0", digest="sha256:" + lock["zip_sha256"])
        for bad_run, bad_item in (({"head_sha": "0" * 40}, {}), ({}, {"expired": True}),
                                  ({}, {"workflow_run": {"id": 1}}), ({}, {"digest": ""})):
            responses = [json.dumps(run | bad_run), json.dumps(item | bad_item)]
            with patch.object(original, "api", side_effect=responses), self.assertRaises(SystemExit):
                original.fetch(lock)


if __name__ == "__main__":
    unittest.main()
