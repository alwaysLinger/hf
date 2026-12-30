"""Offline regressions for the quiet comparison, including partial and repeated pairs."""
from pathlib import Path
import tempfile
import unittest

import sustained_report as replay


def side(i, *, arm="stock", period="all", delta=0, bounded=True):
    def change(kind):
        limit = 20 if kind == "single" else 10
        point = dict(before=100_000, delta=delta if kind == period else 0)
        return {"change": dict(**point, exceeded=replay.old["paired"]["exceeds"](point, limit))}

    def empty():
        return dict(cycles=[change(None)], all=change(None), later=change(None))

    cases = {name: empty() for name in replay.ARMS}
    cases[arm] = dict(cycles=[change("single")], all=change("all"), later=change("later"))
    return dict(name=f"r{i}", group="outage" if i in (1, 2, 5) else "control", cases=cases,
                resources={name: {"bounded": bounded} for name in replay.ARMS})


class Comparison(unittest.TestCase):
    def test_partial_prefix_and_extra_files(self):
        with tempfile.TemporaryDirectory() as tmp:
            root = Path(tmp)
            (root/"quiet/r0").mkdir(parents=True)
            self.assertEqual(replay.inventory(root, False, "progress"), [root/"quiet/r0"])
            for stage in ("screen", "final", "unknown"):
                with self.assertRaises(ValueError):
                    replay.inventory(root, False, stage)
            (root/"quiet/r2").mkdir()
            with self.assertRaises(ValueError):
                replay.inventory(root, False, "progress")
            (root/"quiet/r1").mkdir()
            with self.assertRaises(ValueError):
                replay.inventory(root, True, "progress")
            (root/"quiet/r0/foreign").symlink_to(root)
            with self.assertRaises(ValueError):
                replay.inventory(root, False, "progress")

    def test_no_partial_alerts_and_no_extra_pair(self):
        one = replay.decisions([side(0, delta=11_000)], False, "progress")
        self.assertEqual(one["checks"]["pairs"], [])
        self.assertFalse(one["repeat"])
        pair = [side(0, delta=10_000), side(1, delta=20_000, period="single")]
        self.assertFalse(replay.decisions(pair, False, "final")["repeat"])
        with self.assertRaises(ValueError):
            replay.decisions(pair+[side(2)], False, "progress")

    def test_thresholds_reversal_and_repetition(self):
        for period, delta in [("all", 10_001), ("later", 10_001), ("single", 20_001)]:
            pair = [side(0, delta=-500), side(1, period=period, delta=delta)]
            self.assertTrue(replay.decisions(pair, False, "screen")["repeat"])
            with self.assertRaises(ValueError):
                replay.decisions(pair, False, "final")
            # r2 is an outage with the opposite lead order. An alert in a
            # different arm or the other group never counts as a match.
            trials = pair + [side(2, period=period, arm="detail", delta=delta),
                             side(3, period=period, delta=delta), side(4), side(5)]
            self.assertEqual(replay.decisions(trials, False, "final")["checks"]["repeated"], [])
            trials[2] = side(2, period=period, delta=delta)
            result = replay.decisions(trials, False, "final")
            self.assertEqual(result["checks"]["repeated"], [f"stock/outage/{period}"])
            if period == "all":
                self.assertEqual(result["checks"]["pairs"][0]["net_us"]["stock"]["all"], delta+500)

    def test_resources_and_smoke(self):
        pair = [side(0, delta=11_000), side(1, bounded=False)]
        actual = replay.decisions(pair, False, "progress")
        self.assertFalse(actual["safe"])
        self.assertFalse(actual["repeat"])
        with self.assertRaises(ValueError):
            replay.decisions(pair, False, "final")
        with self.assertRaises(ValueError):
            replay.decisions(pair+[side(2)], False, "progress")
        short = replay.decisions(pair, True, "final")
        self.assertIsNone(short["safe"])
        self.assertIsNone(short["bounded"])
        self.assertFalse(short["repeat"])

    def test_profile_and_monotonic_origin(self):
        record = dict(cycle=100, window="pre12", seconds=270, start_ms=5)
        mirror = dict(cycle=100, phase="pre12", zero=1, duration_ms=270_000, start_ns=5_000_001, sync_count=0)
        meta = dict(base=replay.session.BASE, trial="r0", load="quiet", smoke=False, profile="A",
                    protocol=replay.sustained.PROTOCOL, sources={}, windows=[mirror],
                    pids=dict(detail=1, stock=2), peer=12345)
        replay.metadata(meta, "r0", False, {}, [record])
        for bad in (dict(profile="C"), dict(protocol=replay.session.PROTOCOL), dict(load="sync"),
                    dict(pids=dict(detail=1, stock=1)), dict(windows=[dict(mirror, start_ns=5_000_002)])):
            with self.assertRaises(ValueError):
                replay.metadata(meta | bad, "r0", False, {}, [record])

    def test_overlapping_runs_and_reused_server(self):
        run = dict.fromkeys(replay.old["CONFIG"])
        run.update(started="2026-12-28T01:00:00+00:00", finished="2026-12-28T02:01:00+00:00",
                   disk={"queue/logical_block_size": "4096", "queue/physical_block_size": "4096"},
                   windows=[{"before": {"redis_version": "8.0.1", "run_id": "1"*40}}])
        servers = set()
        _, end = replay.environment(run, False, servers, None)
        for seen, previous in [(servers, None), (set(), end)]:
            with self.assertRaises(ValueError):
                replay.environment(run, False, seen, previous)
        run["disk"]["queue/logical_block_size"] = "512"
        with self.assertRaises(ValueError):
            replay.environment(run, False, set(), None)


if __name__ == "__main__":
    unittest.main()
