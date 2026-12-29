"""Exercise replay integrity failures without fetching the archival commit."""

from hashlib import sha256
import importlib.util
from pathlib import Path
import subprocess
import tempfile
import unittest
from unittest.mock import patch

spec = importlib.util.spec_from_file_location("replay", Path(__file__).with_name("replay-history.py"))
replay = importlib.util.module_from_spec(spec)
spec.loader.exec_module(replay)


class SnapshotTest(unittest.TestCase):
    def setUp(self):
        tmp = tempfile.TemporaryDirectory()
        self.addCleanup(tmp.cleanup)
        self.root = Path(tmp.name)
        self.repo = self.root / "source"
        self.out = self.root / "restored"
        self.out.mkdir()
        self.name = "data/part.xz.b64"
        self.data = b"frozen\n"
        subprocess.run(["git", "init", "-q", self.repo], check=True)
        path = self.repo / self.name
        path.parent.mkdir()
        path.write_bytes(self.data)
        subprocess.run(["git", "add", self.name], cwd=self.repo, check=True)
        tree = subprocess.check_output(["git", "write-tree"], cwd=self.repo, text=True).strip()
        commit = subprocess.check_output(
            ["git", "-c", "user.name=fixture", "-c", "user.email=fixture@example.invalid",
             "commit-tree", tree, "-m", "test input"], cwd=self.repo, text=True).strip()
        path.write_bytes(b"uncommitted work\n")
        self.sums = f"{sha256(self.data).hexdigest()}  {self.name}\n".encode()
        pin = patch.multiple(replay, ROOT=self.repo, COMMIT=commit, MANIFEST=sha256(self.sums).hexdigest())
        pin.start()
        self.addCleanup(pin.stop)
        self.digests = replay.restore(self.out)

    def test_frozen_blobs_and_current_work_are_independent(self):
        self.assertEqual(replay.verify(self.out, self.digests), self.sums)
        self.assertEqual((self.out / self.name).read_bytes(), self.data)
        self.assertEqual((self.repo / self.name).read_bytes(), b"uncommitted work\n")

    def test_missing_or_corrupt_volume_reports_path(self):
        part = self.out / self.name
        part.unlink()
        with self.assertRaisesRegex(SystemExit, self.name):
            replay.verify(self.out, self.digests)
        part.write_bytes(b"truncated")
        with self.assertRaisesRegex(SystemExit, self.name):
            replay.verify(self.out, self.digests)

    def test_manifest_cannot_repin_modified_volume(self):
        (self.out / self.name).write_bytes(b"other")
        with self.assertRaisesRegex(SystemExit, "manifest SHA-256"):
            replay.verify(self.out, {self.name: sha256(b"other").hexdigest()})

    def test_extra_files_and_links_are_rejected(self):
        extra = self.out / "unexpected.py"
        extra.touch()
        with self.assertRaisesRegex(SystemExit, extra.name):
            replay.verify(self.out, self.digests)
        extra.unlink()
        part = self.out / self.name
        part.unlink()
        part.symlink_to(self.repo / self.name)
        with self.assertRaisesRegex(SystemExit, self.name):
            replay.verify(self.out, self.digests)

    def test_detached_checkout_is_clean_and_rejects_extras(self):
        worktree = self.root / "history"
        replay.checkout(worktree)
        self.assertEqual(subprocess.check_output(["git", "status", "--porcelain"], cwd=worktree), b"")
        self.assertEqual(subprocess.check_output(["git", "branch", "--show-current"], cwd=worktree), b"")
        self.assertEqual((self.repo / self.name).read_bytes(), b"uncommitted work\n")
        with self.assertRaisesRegex(SystemExit, "already exists"):
            replay.checkout(worktree)
        with self.assertRaisesRegex(SystemExit, r"\.git"):
            replay.verify(worktree, self.digests)
        (worktree / "data" / ".git").touch()
        with self.assertRaisesRegex(SystemExit, r"data/\.git"):
            replay.verify(worktree, self.digests, worktree=True)


if __name__ == "__main__":
    unittest.main()
