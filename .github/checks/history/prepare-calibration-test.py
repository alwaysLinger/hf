"""Check the calibration overlay without Git, Docker, a network or a historical checkout."""
from hashlib import sha256
import importlib.util
import json
from pathlib import Path
import tempfile
import unittest
from unittest.mock import Mock, patch

from calibration import frame_gaps


HERE = Path(__file__).resolve().parent
spec = importlib.util.spec_from_file_location("calibration", HERE / "prepare-calibration.py")
cal = importlib.util.module_from_spec(spec)
with patch("runpy.run_path", return_value={"ROOT": HERE}):
    spec.loader.exec_module(cal)
SOURCE = cal.SOURCE


def digest(data):
    return sha256(data).hexdigest()


def inventory():
    rows = [line.split("  ") for line in (SOURCE / "inputs.sha256").read_text().splitlines()]
    return {name: value for value, name in rows}


class Inputs(unittest.TestCase):
    def test_measured_overlay(self):
        manifest = inventory()
        self.assertEqual(digest((SOURCE / "inputs.sha256").read_bytes()), cal.INPUTS_SHA256)
        self.assertEqual(digest((SOURCE / "readers.patch").read_bytes()), cal.PATCH_SHA256)
        self.assertTrue(cal.READERS <= manifest.keys())
        self.assertIn("src/queue/reliable/transition.lua", manifest)
        self.assertEqual(len(set(cal.OVERLAY.values())), len(cal.OVERLAY))
        self.assertEqual(set(cal.ARCHIVED), {"build.sh", "probe-test.sh"})
        for name, path in cal.OVERLAY.items():
            with self.subTest(name=name):
                if name in cal.ARCHIVED:
                    self.assertFalse((SOURCE / name).exists())
                    self.assertIn(path, manifest)
                else:
                    self.assertEqual(digest((SOURCE / name).read_bytes()), manifest[path])
        self.assertNotIn("scripts/m53-tail.py", manifest)

    def test_application_and_coverage(self):
        protocol = json.loads((SOURCE / "protocol.json").read_bytes())
        fixture = json.loads((SOURCE / "fixture.json").read_bytes())
        self.assertEqual(protocol["candidate"], cal.APP)
        self.assertEqual(fixture["candidate"], cal.APP)
        for name in ("probe.patch", "probe53.go.tmpl"):
            self.assertEqual(fixture["sources"][name], inventory()[cal.OVERLAY[name]])
        self.assertEqual(protocol["observer_period_ms"], 4)
        self.assertEqual(protocol["clock_limit_ns"], 1_000_000)
        self.assertEqual(protocol["natural_finish_above_ms"], 20)
        self.assertIs(protocol["require_nonempty"], True)
        self.assertEqual(protocol["min_coverage_percent"], 80)
        self.assertEqual(protocol["diagnostic_only"]["profiles"], ["k2", "k4", "k6"])


class MissingFrames(unittest.TestCase):
    frames = [(1, 1, 0), (5, 2, 1), (32, 3, 23), (36, 1, 0)]

    def test_between_scans_and_overrun(self):
        gap = frame_gaps.explain(self.frames, (1, 3), 7, 32)
        self.assertEqual(gap["reason"], "between_scans")
        self.assertEqual((gap["previous_seq"], gap["next_seq"], gap["start_gap_ns"]), (1, 2, 27))
        self.assertEqual((gap["previous_end_ns"], gap["next_start_ns"], gap["next_late_ns"]), (0, 25, 23))
        self.assertEqual(frame_gaps.explain(self.frames, (1, 3), 7, 34)["reason"], "scan_crosses_end")

    def test_partial_frame_at_start(self):
        self.assertEqual(frame_gaps.explain(self.frames, (1, 3), 6, 31)["reason"], "scan_crosses_start")

    def test_generation_and_exact_boundaries(self):
        self.assertEqual(frame_gaps.explain(self.frames, (1, 2), 32, 35)["reason"], "outside_generation")
        with self.assertRaisesRegex(ValueError, "complete"):
            frame_gaps.explain(self.frames, (1, 3), 32, 35)
        for bounds in ((0, 2), (8, 7), (7, 37)):
            with self.assertRaises(ValueError):
                frame_gaps.explain(self.frames, (1, 3), *bounds)

    def test_reject_tampering_and_formal_input(self):
        with tempfile.TemporaryDirectory() as tmp:
            path = Path(tmp) / "summary.json"
            path.write_bytes(b'{"diagnostic_only":false}')
            with self.assertRaisesRegex(ValueError, "independent"):
                frame_gaps.analyze(path.parent, digest(path.read_bytes()))
            with self.assertRaisesRegex(ValueError, "unverified"):
                frame_gaps.analyze(path.parent, "0"*64)


class Restoration(unittest.TestCase):
    def setUp(self):
        tmp = Path(self.enterContext(tempfile.TemporaryDirectory())).resolve()
        self.repo = tmp / "checkout"
        self.source = self.repo / "calibration"
        self.source.mkdir(parents=True)
        self.target = tmp / "restored"
        self.files = {name: (name + "\n").encode() for name in inventory()}
        for name, relative in cal.OVERLAY.items():
            if name not in cal.ARCHIVED:
                (self.source / name).write_bytes(self.files[relative])
        (self.source / "tails.py").write_bytes(b"analysis only\n")
        self.patch = b"mock reader update\n"
        (self.source / "readers.patch").write_bytes(self.patch)
        self.lines = [f"{digest(data)}  {name}\n" for name, data in self.files.items()]
        self.manifest = self.source / "inputs.sha256"
        self.manifest.write_text("".join(self.lines))
        self.restore = Mock(side_effect=self.restore_files)
        self.audit = Mock()
        snapshot = dict(COMMIT=cal.BASE, restore=self.restore, verify=self.audit)
        self.enterContext(patch.multiple(cal, ROOT=self.repo, SOURCE=self.source, SNAPSHOT=snapshot,
                                         INPUTS_SHA256=digest(self.manifest.read_bytes()),
                                         PATCH_SHA256=digest(self.patch)))
        self.git = self.enterContext(patch.object(cal.subprocess, "run", side_effect=self.apply))
        self.objects = self.enterContext(patch.object(cal.subprocess, "check_output", side_effect=self.blob))

    def blob(self, command, *, env):
        self.assertEqual(command[:-1], ["git", "--no-replace-objects", "-C", str(self.repo), "cat-file", "blob"])
        self.assertEqual(env["GIT_NO_LAZY_FETCH"], "1")
        self.assertEqual(env["GIT_ALLOW_PROTOCOL"], "")
        name = command[-1].split("/")[-1]
        self.assertIn(name, cal.ARCHIVED)
        self.assertEqual(command[-1], f"{cal.SCRIPT_COMMIT}:.github/checks/history/calibration/{name}")
        return self.files[cal.OVERLAY[name]]

    def restore_files(self, target):
        for relative, data in self.files.items():
            if relative not in cal.OVERLAY.values():
                path = target / relative
                path.parent.mkdir(parents=True, exist_ok=True)
                path.write_bytes(b"old reader\n" if relative in cal.READERS else data)
        return {"snapshot": "mock"}

    def apply(self, command, *, cwd, input, check):
        self.assertEqual(command[:2], ["git", "apply"])
        self.assertTrue(check)
        self.assertEqual(input, self.patch)
        self.audit.assert_called_once_with(cwd, {"snapshot": "mock"})
        for relative in cal.READERS:
            (cwd / relative).write_bytes(self.files[relative])

    def test_restore(self):
        cal.prepare(self.target, False)
        self.assertEqual(self.objects.call_count, 2)
        self.git.assert_called_once()
        for relative, data in self.files.items():
            self.assertEqual((self.target / relative).read_bytes(), data)
        self.assertEqual((self.target / "scripts/m53-tail.py").read_bytes(), b"analysis only\n")

    def test_missing_commit_does_not_fall_back_to_checkout(self):
        for name in cal.ARCHIVED:
            (self.source / name).write_bytes(self.files[cal.OVERLAY[name]])
        self.objects.side_effect = cal.subprocess.CalledProcessError(128, "git")
        with self.assertRaisesRegex(SystemExit, f"git fetch --no-tags --depth=1 origin {cal.SCRIPT_COMMIT}"):
            cal.prepare(self.target, False)
        self.restore.assert_not_called()
        self.assertFalse(self.target.exists())

    def test_archived_scripts_checked_before_restore(self):
        for name in cal.ARCHIVED:
            with self.subTest(name=name), patch.dict(self.files, {cal.OVERLAY[name]: b"changed\n"}):
                with self.assertRaisesRegex(ValueError, f"{name}: incorrect SHA-256"):
                    cal.prepare(self.target, False)
                self.restore.assert_not_called()
                self.assertFalse(self.target.exists())

    def test_protected_targets(self):
        self.target.mkdir()
        sentinel = self.target / "existing"
        sentinel.write_bytes(b"untouched")
        link = self.target.parent / "alias"
        link.symlink_to(self.repo, target_is_directory=True)
        dangling = self.target.parent / "dangling"
        dangling.symlink_to(self.target.parent / "absent")
        for output in (self.target, sentinel, Path("relative"), self.repo / "child", link / "child", dangling):
            with self.subTest(path=output), self.assertRaises(ValueError):
                cal.prepare(output, False)
        self.restore.assert_not_called()
        self.git.assert_not_called()
        self.objects.assert_not_called()
        self.assertEqual(sentinel.read_bytes(), b"untouched")
        self.assertFalse(dangling.exists())

    def test_wrong_snapshot(self):
        with patch.dict(cal.SNAPSHOT, COMMIT=cal.APP), self.assertRaises(ValueError):
            cal.prepare(self.target, False)
        self.restore.assert_not_called()
        self.assertFalse(self.target.exists())

    def test_existing_overlay_preserved(self):
        occupied = self.target / cal.OVERLAY["build.sh"]
        occupied.parent.mkdir(parents=True)
        occupied.write_bytes(b"untouched")
        with self.assertRaises(FileExistsError):
            cal.install(self.target, cal.archived_scripts())
        self.assertEqual(occupied.read_bytes(), b"untouched")
        self.git.assert_not_called()

    def test_manifest_pin_and_inventory(self):
        cal.prepare(self.target, False)
        self.manifest.write_text("".join(reversed(self.lines)))
        with self.assertRaises(ValueError):
            cal.verify(self.target)
        # Even with the synthetic manifest pin updated, the inventory rules apply.
        for change in (self.lines[:-1], self.lines + [self.lines[0]],
                       [self.lines[0].split("  ")[0] + "  ../outside\n", *self.lines[1:]]):
            self.manifest.write_text("".join(change))
            with patch.object(cal, "INPUTS_SHA256", digest(self.manifest.read_bytes())), self.assertRaises(ValueError):
                cal.verify(self.target)

    def test_bad_patch_rejected_before_git(self):
        (self.source / "readers.patch").write_bytes(b"different patch\n")
        with self.assertRaises(ValueError):
            cal.prepare(self.target, False)
        self.git.assert_not_called()

    def test_changed_missing_or_linked_file(self):
        cal.prepare(self.target, False)
        path = self.target / cal.OVERLAY["observer.py"]
        saved = path.with_name("renamed.py")
        path.rename(saved)
        with self.assertRaises(ValueError):
            cal.verify(self.target)
        path.symlink_to(saved)
        with self.assertRaises(ValueError):
            cal.verify(self.target)
        path.unlink()
        path.write_bytes(b"changed\n")
        with self.assertRaises(ValueError):
            cal.verify(self.target)

    def test_directory_link(self):
        cal.prepare(self.target, False)
        scripts = self.target / "scripts"
        moved = scripts.rename(self.target / "other")
        scripts.symlink_to(moved, target_is_directory=True)
        with self.assertRaises(ValueError):
            cal.verify(self.target)

    def test_linked_source_rejected(self):
        path = self.source / "observer.py"
        moved = path.rename(self.source / "alias.py")
        path.symlink_to(moved)
        with self.assertRaises(ValueError):
            cal.prepare(self.target, False)
        self.git.assert_not_called()


if __name__ == "__main__":
    unittest.main()
