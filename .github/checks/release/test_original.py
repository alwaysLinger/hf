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
        self.files["candidate.json"] = json.dumps(candidate).encode()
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
        self.lock["zip_sha256"] = sha256(raw).hexdigest()
        return raw

    def test_archive(self):
        with tempfile.TemporaryDirectory() as tmp:
            out = Path(tmp) / "verified"
            original.verify(self.archive(), self.lock, out)
            self.assertEqual({p.name: p.read_bytes() for p in out.iterdir()}, self.files)
            with self.assertRaises(FileExistsError):
                original.verify(self.archive(), self.lock, out)

    def test_reject_before_writing(self):
        binary = next(iter(self.lock["candidate"]["checksums"]))
        with tempfile.TemporaryDirectory() as tmp:
            out = Path(tmp) / "unverified"
            with self.assertRaisesRegex(SystemExit, "artifact digest mismatch"):
                original.verify(self.archive() + b"x", self.lock, out)
            for name, content, reason in (
                ("../bad", b"bad", "unexpected archive members"),
                ("candidate.json", None, "unexpected archive members"),
                ("candidate.json", b"{}", "wrong candidate"),
                ("RELEASE.md", b"new notes", "original notes mismatch"),
                ("SHA256SUMS", b"", "wrong checksum list"),
                (binary, b"altered", "wrong digest for"),
            ):
                with self.subTest(member=name), self.assertRaisesRegex(SystemExit, reason):
                    original.verify(self.archive(**{name: content}), self.lock, out)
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
