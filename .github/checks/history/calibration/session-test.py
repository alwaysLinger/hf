"""Protocol boundary tests, with no dependency services."""
from pathlib import Path
import tempfile
import unittest

import m53_session as s


class SessionTests(unittest.TestCase):
    def test_order(self):
        self.assertEqual([n for load, n in s.diagnostic_order() if load == "sync"], ["k2", "k4", "k6"])
        self.assertEqual([name for _, name in s.diagnostic_order()], ["k2", "k2", "k4", "k4", "k6", "k6"])
        self.assertEqual(len(list(s.order(False))), 18)

    def test_diagnostic_length_cannot_become_formal(self):
        layout = s.replay.old["layout"]
        for version in s.STABLE:
            for _, name in s.diagnostic_order():
                base = layout(version, name, False)
                ext = layout(version, name, False, scale=4)
                self.assertEqual(base[0], "C")
                self.assertEqual(ext[3], tuple(v*4 for v in base[3]))
                self.assertEqual(sum(x[2] for x in ext[2]), 512)
            for name, smoke, scale in [("k2", True, 4), ("r0", False, 4), ("k0", False, 4), ("k2", False, 2)]:
                with self.assertRaises(ValueError):
                    layout(version, name, smoke, scale=scale)

    def test_wrong_build_rejected(self):
        with tempfile.TemporaryDirectory() as folder:
            a = Path(folder)/"fake"
            a.write_text('{"go":"go1.27.0","app_sha256":"'+"0"*64+'"}')
            with self.assertRaises(ValueError):
                s.deployment([a, a], False)

    def test_formal_requires_complete_calibration(self):
        with tempfile.TemporaryDirectory() as folder:
            with self.assertRaises(ValueError):
                s.report(Path(folder), False, "calibration")


if __name__ == "__main__":
    unittest.main()
