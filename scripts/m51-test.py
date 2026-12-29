"""Check that a clean contrast cannot hide a failed stratum or a missed sync slot."""
import unittest
import m51_study as study


class Gate(unittest.TestCase):
    def test_order(self):
        self.assertEqual(list(study.order(False)), [(group, "k"+str(i))
                         for n, groups in enumerate((("quiet", "sync"), ("sync", "quiet"), ("quiet", "sync")))
                         for group in groups for i in range(n*3, n*3+3)])

    def test_gates(self):
        def blocked(**overrides):
            inputs = dict(exceeded=False, lost=10, slots=1000, bounded=True,
                          target=True, errors=0, dropped=0)
            return study.reasons(**(inputs | overrides))
        self.assertFalse(blocked())
        for option in (dict(exceeded=True), dict(lost=11), dict(bounded=False), dict(target=False),
                       dict(target=None), dict(errors=1), dict(dropped=1)):
            self.assertTrue(blocked(**option), option)
        self.assertFalse(blocked(lost=0, slots=0))

    def test_sync(self):
        w = dict(start_ns=1000, duration_ms=150, sync_count=2)
        rows = [[0, 1000, 1000, 1002, 4096], [2, 100001000, 100001001, 100001002, 4096]]
        self.assertEqual(study.sync_stats([w], iter(rows))["lost"], 1)
        for bad in ([*rows, rows[0]], rows[:1], rows[::-1], [rows[0], rows[0]],
                    [[0, 1000, 1000, 100001001, 4096], rows[1]],
                    [rows[0], [2, 100001000, 100001001, 100001002, 42]]):
            with self.assertRaises(ValueError):
                study.sync_stats([w], iter(bad))


if __name__ == "__main__":
    unittest.main()
