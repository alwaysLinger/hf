"""Offline negative controls for the distribution rehearsal."""
import subprocess
import tempfile
import traceback
import unittest
from pathlib import Path
from unittest.mock import patch

from cli6_distribution import (MODULE, PACKAGE, ChecksumMismatch, check_build, check_project_skills,
                               check_remote,
                               check_upgrade, checkout, command, environment, fetch, file_hashes,
                               rollback, snapshot, unpack)


class DistributionTests(unittest.TestCase):
    def test_checkout_identity(self):
        sha = "a" * 40
        actions = {"GITHUB_ACTIONS": "true", "GITHUB_SHA": sha}
        with patch("cli6_distribution.command", side_effect=[sha, ""]) as git:
            self.assertEqual(checkout({}, sha, actions), (sha, False))
            self.assertIn("--ignored=matching", git.call_args.args)
            self.assertIn("--untracked-files=normal", git.call_args.args)
        for status in (" M file", "M  file", "?? untracked", "!! ignored"):
            with patch("cli6_distribution.command", side_effect=[sha, status]):
                self.assertEqual(checkout({}, None, {}), (sha, True))
            for remote, context in ((sha, {}), (None, actions), (None, {"CI": "true"})):
                with self.subTest(status=status, context=context), \
                        patch("cli6_distribution.command", side_effect=[sha, status]), \
                        self.assertRaisesRegex(ValueError, "clean checkout"):
                    checkout({}, remote, context)
        with patch("cli6_distribution.command", return_value=sha):
            for remote in ("", "main", sha[:12], "b" * 40):
                with self.assertRaisesRegex(ValueError, "full HEAD SHA"):
                    checkout({}, remote, {})
            with self.assertRaisesRegex(ValueError, "Actions revision"):
                checkout({}, None, {**actions, "GITHUB_SHA": "b" * 40})

    def test_safe_subprocess_failures(self):
        private = "synthetic-private-value"
        env = environment(dict(HF_MYSQL_DSN=private, GITHUB_TOKEN=private, GIT_DIR=private,
                               GIT_INDEX_FILE=private, OTHER_SECRET=private, GOFLAGS=private))
        self.assertNotIn(private, env.values())
        args = ("go", "mod", "download", "-json", private)
        for problem in (subprocess.TimeoutExpired(args, 1), OSError(private),
                        subprocess.CalledProcessError(1, args)):
            with patch("cli6_distribution.subprocess.run", side_effect=problem):
                try:
                    command(env, ".", *args)
                except RuntimeError:
                    self.assertNotIn(private, traceback.format_exc())
                else:
                    self.fail("child failure accepted")
        output = '{"Error":"https://user:' + private + '@proxy.test/"}'
        result = subprocess.CompletedProcess(args, 1, stdout=output, stderr=private)
        with patch("cli6_distribution.subprocess.run", return_value=result):
            for argv in (args, (private, private)):
                with self.assertRaises(RuntimeError) as failure:
                    command(env, ".", *argv)
                self.assertNotIn(private, str(failure.exception))

    def test_checksum_failure_never_retries(self):
        result = subprocess.CompletedProcess([], 1, stdout='{"Error":"checksum mismatch"}', stderr="")
        with patch("cli6_distribution.subprocess.run", return_value=result) as run, \
                patch("cli6_distribution.time.sleep"), self.assertRaises(ChecksumMismatch):
            fetch({}, ".", "a" * 40)
        run.assert_called_once()

    def test_remote_identity(self):
        sha = "a" * 40
        row = {"Path": MODULE, "Origin": {"Hash": sha}, "Version": "v0.1.0", "Sum": "h1:ok"}
        check_remote(row, sha)
        for change in ({"Origin": {}}, {"Origin": {"Hash": "b" * 40}}, {"Replace": {"Dir": "."}},
                       {"Path": MODULE + "-old"}, {"Sum": ""}, {"Version": ""}):
            with self.subTest(change=change), self.assertRaises(ValueError):
                check_remote({**row, **change}, sha)

    def test_build_identity(self):
        main = {"Path": MODULE, "Version": "v0.1.0", "Sum": "h1:ok"}
        row = {"Path": PACKAGE, "Main": main, "GoVersion": "go1.26.12",
               "Settings": [{"Key": "GOOS", "Value": "linux"}, {"Key": "GOARCH", "Value": "amd64"}]}
        want = ("v0.1.0", "h1:ok", "go1.26.12", "linux/amd64")
        check_build(row, *want)
        for change in ({"Version": "v0.1.1"}, {"Path": "example.org/hf"}, {"Sum": "h1:other"},
                       {"Replace": {"Dir": "../framework"}}):
            with self.subTest(change=change), self.assertRaises(ValueError):
                check_build({**row, "Main": {**main, **change}}, *want)
        for change in ({"Path": MODULE}, {"GoVersion": "go1.27.0"}, {"Settings": []}):
            with self.subTest(change=change), self.assertRaises(ValueError):
                check_build({**row, **change}, *want)

    def test_two_commits_required(self):
        first, second = "1" * 40, "2" * 40
        check_upgrade(first, second)
        for source, target in (("main", second), (first[:12], second), (first, first), (first, "main"), (first, None)):
            with self.subTest(source=source, target=target), self.assertRaises(ValueError):
                check_upgrade(source, target)

    def test_rollback_needs_network_isolation(self):
        with patch("cli6_distribution.sys.platform", "linux"), \
                patch("cli6_distribution.shutil.which", return_value=None), \
                patch("cli6_distribution.command") as run, self.assertRaisesRegex(ValueError, "offline rollback"):
            rollback({"PATH": "/empty"}, Path("."), Path("/test/bin/hf"))
        run.assert_not_called()

    def test_source_cli_skill_entry(self):
        for version, name in (("1.1.9", "hf-framework"), ("1.2.0", "hf-assistant")):
            with self.subTest(version=version), tempfile.TemporaryDirectory() as work:
                app = Path(work)
                skills = dict(source="bundled", installed_version=version, skills=[name])
                root = app / ".agents/skills"
                (root / name).mkdir(parents=True)
                (root / name / "SKILL.md").touch()
                self.assertEqual(check_project_skills(app, skills), version)
                (root / "hf-extra").mkdir()
                (root / "hf-extra/SKILL.md").touch()
                with self.assertRaisesRegex(ValueError, "unexpected project skill"):
                    check_project_skills(app, skills)

    def test_app_mutation_and_bad_archive(self):
        with tempfile.TemporaryDirectory() as work:
            root = Path(work)
            for name in ("go.mod", "go.sum", "dist/app", "dist/SHA256SUMS", "modules/logic.go",
                         "framework/go.mod", "wired/manifest.json", ".agents/skills/.hf-skills.json",
                         ".agents/skills/hf-assistant/SKILL.md"):
                file = root / name
                file.parent.mkdir(parents=True, exist_ok=True)
                file.write_bytes(b"a")
                self.assertIn(name, file_hashes(root))
                before = snapshot(root)
                file.write_bytes(b"b")
                self.assertNotEqual(before, snapshot(root), name)
            archive = root / "hf.tar.gz"
            archive.write_bytes(b"corrupt")
            with self.assertRaisesRegex(ValueError, "checksum"):
                unpack(archive, "0" * 64, root / "hf")
            self.assertFalse((root / "hf").exists())


if __name__ == "__main__":
    unittest.main()
