"""Regression tests for pooled tail selection and interval alignment."""
from pathlib import Path
import runpy
import unittest

report = runpy.run_path(str(Path(__file__).with_name("m44-report.py")))


class Analysis(unittest.TestCase):
    def test_common_wait_requires_separate_partitions(self):
        ms = 1_000_000
        rows = [dict(id=i, job=dict(duration_ns=30*ms, network_ns=n*ms),
                     costs=dict(finish=12*ms)) for i, n in enumerate((21, 15))]
        a = (2*ms, 14*ms, "finish", 16, 0)
        b = (9*ms, 21*ms, "finish", 17, 1)
        common = report["common_wait"]
        self.assertEqual(common([a], rows), (0, []))
        self.assertEqual(common([a, (*b[:3], 16, 1)], rows), (0, []))
        self.assertEqual(common([a, (b[0]+1, *b[1:])], rows), (0, []))
        width, calls = common([a, b], rows)
        self.assertEqual(width, 5*ms)
        self.assertEqual([r["network_min_ns"] for r in calls], [3*ms, 0])

    def test_pooled_tail(self):
        # Same second, worker and latency across cycles. Only the two slow
        # batches should contribute to host means, with the earlier as focus.
        def batch(cycle, value):
            names = ("bin_max_ps", "redo_max_ps", "pool_ns", "gc", "pause_ns", "slow", "throttled_us")
            rows = [dict(id=f"c{cycle}-{i}", slot=i, job_us=value if i == 0 else 1,
                         wait_ns=0, inbox_ns=0, ack_ns=0, commit_ns=0, rest=1000) for i in range(40)]
            return dict(cycle=cycle, tick=3, rows=rows, **dict.fromkeys(names, value))

        a, b, c = batch(0, 1), batch(3, 9), batch(4, 9)
        summary = report["tail"]([a, b, c], False)
        self.assertEqual(summary["ticks"], [(3, 3), (4, 3)])
        self.assertEqual(summary["host"]["pool_ns"], 9)
        self.assertEqual(summary["ids"], ["c4-0", "c3-0"])
        self.assertEqual(summary["focus"]["selected"], 1)
        self.assertEqual(summary["focus"]["cycle"], 3)
        self.assertEqual(summary["focus"]["p99_id"], "c3-0")
        with self.assertRaisesRegex(ValueError, "duplicate batch"):
            report["tail"]([a, b, b], False)

    def test_interior_extrema(self):
        row = dict(alignment=(1, 15), wait_ns=3, ack_ns=2, rest=45, costs=dict(ack=4),
                   detail=dict(lock_ns=12, inbox_start_ns=20, inbox_end_ns=27, ack_start_ns=36, ack_end_ns=40),
                   job=dict(runnable_ns=9, timeline=[(1, 5), (17, 19), (24, 27)]))
        excluded = set(range(12, 15)) | set(range(20, 27)) | set(range(36, 40))
        actual = [sum(n+offset not in excluded for a, b in row["job"]["timeline"] for n in range(a, b))
                  for offset in range(1, 16)]
        self.assertEqual(report["runnable_bounds"](row), (min(actual), max(actual)))
        row["alignment"] = (2, 1)
        self.assertEqual(report["runnable_bounds"](row), (0, 9))


if __name__ == "__main__":
    unittest.main()
