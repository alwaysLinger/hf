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


if __name__ == "__main__":
    unittest.main()
