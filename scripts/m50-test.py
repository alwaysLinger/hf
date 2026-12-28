"""M50 negative controls. Only files and synthetic intervals are needed."""
from pathlib import Path
import runpy
import tempfile
import unittest
from unittest.mock import Mock, patch

import m50_study as study
from m50_study import gap, batches, classify, costs, quantiles, schedule, series, MS
from m49_watch import Ambiguous

runner = runpy.run_path(str(Path(__file__).with_name("m50-run.py")))


class Replay(unittest.TestCase):
    def test_baseline(self):
        with patch.object(study, "BASE", "pending"):
            with self.assertRaisesRegex(ValueError, "baseline"):
                study.sources(False)
            self.assertTrue(study.sources(True))
        with patch.object(study, "BASE", "f"*40):
            self.assertTrue(study.sources(False))

    def test_expired_target(self):
        client = Mock()
        with patch.object(runner["time"], "monotonic_ns", return_value=500*MS), \
                patch.dict(runner["event"].__globals__, pending=lambda _: 0), \
                self.assertRaisesRegex(ValueError, "expired"):
            runner["event"](client, 410*MS, 0, 50, 410)
        client.sendall.assert_not_called()

        def result(sent):
            row = dict(seq=0, due=410*MS, phase_ms=410, hold_ms=50, before=0, queued=7,
                       pending=7, read=7, drained=0, after=0, sent=sent, start=sent,
                       stop=sent+50*MS, idle=sent+50*MS, end=sent+70*MS)
            row.update({key+"_wall": row[key] for key in ("start", "stop", "idle", "end")})
            return study.windows(row, 0, 50, 410, 0, 0, 600*MS, None, 99, 0)
        self.assertEqual(result(415*MS), ("unobserved",)*2)
        self.assertEqual(result(499*MS), ("phase",)*2)
        with self.assertRaisesRegex(ValueError, "expired"):
            result(500*MS)

    def test_observer_identity(self):
        both = (101, 105, 0, {98: (0, 0), 99: (0, 0)})
        ref = (110, 115, 0, {98: (0, 0)})
        target = (120, 121, 0, {99: (0, 0)})
        trace = [both, ref, target]
        study.check_ports("B", trace, 99, 98)
        study.check_ports("C", [target], 99, 98)
        for mode, frames, client, reference in (("B", trace, 98, 98), ("B", trace, 97, 98),
                                                ("B", [ref], 99, 98), ("C", [ref], 99, 98)):
            with self.assertRaises(ValueError):
                study.check_ports(mode, frames, client, reference)
        self.assertEqual(gap(trace, 100, 130, 99), 15)

    def test_balanced(self):
        jobs = schedule(False)
        self.assertEqual(len(jobs), 18)
        for sync in (False, True):
            self.assertEqual("".join(tag for active, tag in jobs if active == sync), "ABCBCACAB")
        self.assertEqual(len(batches(False)), 30)
        self.assertEqual(len(set(batches(False))), 15)
        self.assertEqual(len(batches(True)), 3)

    def test_full_interval_and_target(self):
        def read(*samples):
            trace = [(a, b, 0, ports) for a, b, ports in samples]
            return classify(trace, 100, 120, 99, 7)
        good = {99: (0, 7)}
        self.assertEqual(read((100, 120, good)), "hit")
        self.assertEqual(read((99, 110, good), (119, 121, good)), "no_frame")
        self.assertEqual(read((101, 110, {98: (0, 7)})), "missing")
        self.assertEqual(read((101, 112, Ambiguous())), "ambiguous")
        self.assertEqual(read((101, 105, good), (107, 115, {99: (0, 0)})), "wrong")
        self.assertEqual(classify([(110, 119, 0, good)], 100, 120, 99, 0), "wrong")

    def test_window_gap(self):
        trace = [(a, b, 0, {99: (0, 0)}) for a, b in ((1, 4), (110, 115), (119, 121), (400, 405))]
        self.assertEqual(gap(trace, 100, 130, 99), 10)
        self.assertEqual(gap(trace, 105, 140, 99), 19)
        self.assertEqual(gap(trace, 115, 119, 99), 4)

    def test_cost_boundary(self):
        self.assertEqual(quantiles(list(range(1, 101))), dict(p50=50, p95=95, p99=99))
        self.assertFalse(costs(100*MS, 110*MS)["exceeded"])
        self.assertFalse(costs(200*MS, 211*MS)["exceeded"])
        self.assertTrue(costs(100*MS, 110*MS+1)["exceeded"])

    def test_scheduled_replies(self):
        with tempfile.TemporaryDirectory() as temp:
            f = Path(temp)/"ping.csv"
            header = "seq,scheduled_ns,start_ns,end_ns,result\n"
            row = "0,100,101,108,7\n"
            f.write_text(header+row)
            self.assertEqual(series(f, 100, 20, False), ([7], [8], 1))
            for bad in ("", row+row, row.replace(",7\n", ",6\n"),
                        row.replace("100", "99"), row.replace("108", "100")):
                f.write_text(header+bad)
                with self.assertRaises(ValueError):
                    series(f, 100, 20, False)


if __name__ == "__main__":
    unittest.main()
