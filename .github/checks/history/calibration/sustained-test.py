"""Offline boundary checks. Run with the verified calibration scripts on PYTHONPATH."""
from pathlib import Path
import tempfile
import unittest
from unittest.mock import patch

import sustained as a


class Admission(unittest.TestCase):
    def test_order(self):
        for go, first in zip(a.study.STABLE, (False, True), strict=True):
            self.assertEqual([a.schedule(go, i, False)[0] for i in range(6)],
                             [first, not first, not first, first, first, not first])
            for i in range(6):
                outage, plan = a.schedule(go, i, False)
                self.assertEqual(len(plan), 24)
                self.assertEqual(sum(s for _, _, s, _ in plan), 3648)
                self.assertEqual(sum(p == "offline" for _, p, _, _ in plan), 6 * outage)
        for i in (-1, 6):
            with self.assertRaises(ValueError):
                a.schedule("go1.26.12", i, False)

    def test_explicit_recheck(self):
        for safe, repeat, smoke, expected in [(True, True, False, 6), (True, False, False, 2),
                                              (False, True, False, 2), (True, True, True, 2)]:
            self.assertEqual(a.limit(dict(safe=safe, repeat=repeat), smoke), expected)

    def test_incomplete_run_not_replaced(self):
        with tempfile.TemporaryDirectory() as tmp:
            folder = Path(tmp)
            (folder/"quiet/r0").mkdir(parents=True)
            with patch("sustained.study.driver", {"trial": self.fail}):
                with self.assertRaises(FileExistsError):
                    a.collect(Path(tmp), folder, True, 0)

    def test_sources(self):
        self.assertEqual(a.sources()["sustained.py"], a.digest(Path(a.__file__)))
        self.assertNotEqual(a.PROTOCOL, a.study.PROTOCOL)


if __name__ == "__main__":
    unittest.main()
