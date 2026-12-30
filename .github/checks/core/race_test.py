"""Exercise the CI reporting path without a toolchain or network."""
import contextlib
import io
import json
import os
from pathlib import Path
import tempfile
import unittest
from unittest.mock import patch

import race
import support


class RaceReportTest(unittest.TestCase):
    def test_summary_and_failures(self):
        events = [
            dict(Action="pass", Test="TestFast", Elapsed=0.1),
            dict(Action="pass", Test="TestSlow/sub", Elapsed=2),
            dict(Action="pass", Test="TestSlow", Elapsed=3),
            dict(Action="skip", Test="TestLive"),
            dict(Action="output", Test="TestBroken", Output="fixture_test.go:42: mismatch\n"),
            dict(Action="fail", Test="TestBroken", Elapsed=1),
            dict(Action="fail", Elapsed=4),
            dict(Action="build-output", Output="cannot compile\n"),
        ]
        with tempfile.TemporaryDirectory() as directory:
            path = Path(directory) / "summary"
            with patch.dict(os.environ, GITHUB_STEP_SUMMARY=str(path)), \
                    patch("race.subprocess.Popen") as popen, contextlib.redirect_stdout(io.StringIO()) as log:
                proc = popen.return_value.__enter__.return_value
                proc.stdout = [json.dumps(dict(e, Package="example.org/app")) for e in events]
                proc.wait.return_value = 17
                self.assertEqual(race.main("workspace", "./...", "./labs/test/..."), 17)
                self.assertEqual(popen.call_args.args[0], [
                    "go", "test", "-race", "-count=1", "-timeout=20m", "-json", "./...", "./labs/test/...",
                ])
            summary = path.read_text()
        self.assertIn("go test failed (exit 17)", summary)
        self.assertIn("2 passed, 1 skipped, 1 failed", summary)
        self.assertLess(summary.index("TestSlow"), summary.index("TestFast"))
        self.assertNotIn("/sub", summary)
        for diagnostic in ("fixture_test.go:42", "cannot compile"):
            self.assertIn(diagnostic, log.getvalue())
            self.assertNotIn(diagnostic, summary)

    def test_required_results(self):
        package = "github.com/hyperf/hf/governance"
        name = "TestRetryInterruption"
        required = support.required(support.selected([name]))
        self.assertEqual(required, {f"governance:{name}{suffix}" for suffix in ("", "/quota", "/cancel")})

        def events(test, outcome="pass", owner=package):
            return [json.dumps(dict(Action=action, Package=owner, Test=test, Elapsed=0.1))
                    for action in ("run", outcome)]

        normal = events(name) + events(name + "/cancel")
        quota = events(name + "/quota")
        end = [json.dumps(dict(Action="pass", Package=package, Elapsed=0.3))]
        for sample, fail in [
            (quota, False), ([], True), (quota * 2, True), (quota[1:], True),
            (events(name + "/quota", "skip"), True),
            (events(name + "/quota", owner="example.org/governance"), True),
        ]:
            summary = io.StringIO()
            self.assertEqual(race.report(normal + sample + end, "core", summary, required, ("./...",)), fail)
            self.assertEqual("/quota" in summary.getvalue(), fail)

        for stream in ([], normal + quota, normal + quota + end * 2):
            summary = io.StringIO()
            self.assertTrue(race.report(stream, "probe", summary, required, ("./governance",)))

        selected = {f"governance:{name}"}
        with patch("sys.stdin", normal + quota + end), contextlib.redirect_stdout(io.StringIO()):
            support.verify_stream("selection", selected)
        bare = [line.replace(package, "governance") for line in normal + quota + end]
        with patch("sys.stdin", bare), self.assertRaises(SystemExit):
            support.verify_stream("selection", selected)

    def test_build_failure_and_absent_package(self):
        for sample, label in [([], "required tests"), ([dict(Action="build-fail")], "Build failed")]:
            summary = io.StringIO()
            self.assertTrue(race.report(map(json.dumps, sample), "workspace", summary, {"app:TestA"}, ("./...",)))
            self.assertIn(label, summary.getvalue())

    def test_local_gate_without_actions(self):
        with patch.dict(os.environ, clear=True), patch("race.subprocess.Popen") as popen, \
                contextlib.redirect_stdout(io.StringIO()):
            proc = popen.return_value.__enter__.return_value
            proc.stdout = []
            proc.wait.return_value = 0
            self.assertEqual(race.main("core", "./..."), 1)


if __name__ == "__main__":
    unittest.main()
