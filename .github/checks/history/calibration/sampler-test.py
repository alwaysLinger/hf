"""Offline controls. Put the verified calibration scripts on PYTHONPATH."""
import json
from pathlib import Path
import tempfile
import unittest

import sampler
import sampling as s


class Conditions(unittest.TestCase):
    def test_interleaving_and_separate_denominators(self):
        a, b = s.STABLE
        pilot = s.schedule("pilot", a, False)
        self.assertEqual([(p["load"], p["placement"]) for p in pilot],
                         [("quiet", "shared"), ("quiet", "pinned"),
                          ("sync", "pinned"), ("sync", "shared")])
        self.assertEqual(s.schedule("pilot", b, False), [pilot[i] for i in (1, 0, 3, 2)])
        self.assertTrue(all(p["scale"] == 1 and p["name"] == "k2" for p in pilot))
        abc = s.schedule("abc", a, False)
        self.assertEqual(len(abc), 18)
        self.assertEqual([p["load"] for p in abc[::3]], ["quiet", "sync", "sync", "quiet", "quiet", "sync"])
        panel = s.schedule("panel", a, True)
        self.assertEqual(len(panel), 6)
        self.assertEqual([p["name"] for p in panel], ["k2", "k2", "k4", "k4", "k6", "k6"])
        self.assertTrue(all(p["scale"] == 4 and p["placement"] == "shared" for p in panel))
        for stage, version, shared in (("abc", "go1.28rc1", False), ("pilot", b, True), ("extra", b, True)):
            with self.assertRaises(ValueError):
                s.schedule(stage, version, shared)

    def test_against_independent_frozen_reader(self):
        for version in s.STABLE:
            for stage, count in (("pilot", 4), ("abc", 18), ("panel", 6)):
                config = sampler.plan(stage, version, 4, False)
                self.assertEqual(len({sampler.location(config, item) for item in config["order"]}), count)
                for item in config["order"]:
                    profile, outage, _, totals = sampler.replay.old["layout"](
                        version, item["name"], False, scale=item["scale"])
                    self.assertFalse(outage)
                    self.assertEqual(totals[3], 128*item["scale"])
                    self.assertEqual(bool(sampler.mask(item, 4)), profile == "C")
        with self.assertRaises(ValueError):
            sampler.plan("abc", s.STABLE[0], 3, False)

    def test_separate_batches_and_coverage(self):
        def call(quality, tick):
            return dict(arm="stock", phase="online", tick=tick, quality=quality,
                        frames=dict(owned=1, tx=7, rx=0))

        trial = dict(name="k2", cases={"stock": {"n": 1408}}, stalls=[])
        self.assertIsNone(sampler.coverage([trial], "stock")["target"])
        trial["stalls"] = [call("valid", 2) for _ in range(4)] + [call("no_frame", 3)]
        result = sampler.coverage([trial], "stock")
        self.assertTrue(result["target"])
        self.assertEqual((result["batches_with_slow"], result["trials_with_slow"]), (2, 1))
        second = dict(trial, name="k4", stalls=[call("clock", 2)])
        result = sampler.coverage([trial, second], "stock")
        self.assertFalse(result["target"])
        self.assertEqual((result["n"], result["valid"], result["clock"]), (6, 4, 1))
        self.assertEqual((result["batches_with_slow"], result["trials_with_slow"]), (3, 2))

    def test_blind_spans_are_not_slow_calls(self):
        # A hypothetical 20 ns call can start in [0,80]. A 21 ns scan
        # doesn't contribute, a scan crossing the edge doesn't fit either.
        frames = [(0, 3, 0), (10, 1, 0), (15, 2, 0), (20, 21, 0), (60, 4, 0), (90, 11, 0)]
        # Eligible starts cover [0,15] and [44,60].
        self.assertEqual(s.blind(frames, (0, 6), 0, 100, 20), (80, 49))
        # The next generation cannot use a complete frame from the previous one.
        self.assertEqual(s.blind(frames, (3, 6), 0, 100, 20), (80, 64))
        self.assertEqual(s.blind(frames, (3, 3), 0, 100, 20), (80, 80))
        self.assertEqual(s.blind(frames, (0, 6), 5, 15, 20), (0, 0))

    def test_partial_and_late_frames(self):
        frames = [(1, 1, 0), (5, 2, 0), (32, 3, 23), (36, 1, 0)]
        record = dict(interval=(7, 34), quality="no_frame", gen=1, arm="stock", id="id")
        miss = s.classify(frames, {("stock", 1): (1, 3)}, record)
        self.assertEqual((miss["reason"], miss["next_late_ns"]), ("scan_crosses_end", 23))
        self.assertEqual(s.classify(frames, {("stock", 1): (1, 1)}, record)["reason"], "outside_generation")
        self.assertEqual(s.classify(frames, {}, dict(record, quality="clock"))["reason"], "clock")
        with self.assertRaises(ValueError):
            s.classify(frames, {("stock", 1): (1, 3)}, dict(record, interval=(7, 35)))
        with self.assertRaises(ValueError):
            s.classify(frames, {("stock", 1): (1, 3)}, dict(record, quality="valid", frames={"n": 1}))

    def test_cumulative_counters(self):
        first = dict(mono_ns=3, usage_usec=50, nr_throttled=3, throttled_usec=12,
                     run_ns=11, delay_ns=4, timeslices=1)
        last = dict(first, mono_ns=52000, nr_throttled=4, delay_ns=11)
        delta = s.difference(first, last)
        self.assertEqual(delta["delay_ns"], 7)
        self.assertEqual(delta["nr_throttled"], 1)
        self.assertIsNone(s.difference(dict(first, delay_ns=None), dict(last, delay_ns=None))["delay_ns"])
        for bad in (dict(last, run_ns=10), dict(last, mono_ns=3), dict(last, timeslices=None)):
            with self.assertRaises(ValueError):
                s.difference(first, bad)

    def test_batch_windows_and_throttles(self):
        path = Path(self.enterContext(tempfile.TemporaryDirectory()))
        record = dict(mono_ns=1, usage_usec=1, nr_throttled=0, throttled_usec=0,
                      run_ns=1, delay_ns=0, timeslices=1)
        first = "c502-stock-0-pre12-000000-00"
        samples = [dict(record, id="pre12"), dict(record, id=first, mono_ns=39*s.MS, nr_throttled=2, timeslices=4)]
        (path/"bursts.csv").write_text(
            "cycle,window,tick,arm,profile,start_ms,end_ms,throttles,throttled_us\n"
            "502,pre12,0,stock,0,1,38,1,7\n")
        (path/"m51.json").write_text(json.dumps(dict(windows=[dict(phase="pre12", zero=0, start_ns=1)])))
        (path/"clocks.json").write_text(json.dumps(dict(anchors={"c502": {"pre12": [[0, 1], [0, 39*s.MS]]}})))
        (path/"observer.csv").write_text(
            "seq,wall_ns,mono_ns,span_ns,mono_span_ns,late_ns,cpu_ns,active,changes\n"
            "0,1,1,1,1,0,1,0,begin\n"
            "1,4000001,4000001,1,1,0,2,1,\n"
            "2,36000001,36000001,1,1,28000000,3,1,\n"
            "3,50000001,50000001,1,1,0,4,0,end\n")
        (path/"lifecycle.csv").write_text(
            "arm,gen,first_seq,end_seq,open_ns,close_ns\nstock,1,1,3,2,37000000\n")
        stall = dict(quality="no_frame", arm="stock", gen=1, id=first[:-1]+"6", interval=[5*s.MS, 33*s.MS])
        trial = dict(profile="C", stalls=[stall], total=dict(bursts=1), observer=dict(max_clock_ns=s.MS))
        result = s.inspect(path, trial, dict(samples=samples))
        self.assertEqual(result["counts"]["delayed_throttled"], 1)
        self.assertEqual(result["counts"]["slow_burst_throttled"], 1)
        self.assertEqual(result["batches"][0]["slow"][0]["reason"], "between_scans")
        self.assertEqual(result["batches"][0]["counters"]["nr_throttled"], 2)
        self.assertEqual(result["batches"][0]["burst"]["throttles"], 1)
        self.assertEqual(result["active"]["max_late_ns"], 28*s.MS)
        self.assertGreater(result["potential"]["stock"]["blind_ns"], 0)
        self.assertEqual(result["schedstat"], "no_delay_recorded")
        trial["observer"]["max_clock_ns"] += 1
        self.assertIsNone(s.inspect(path, trial, dict(samples=samples))["potential"])
        for change in (dict(id="wrong"), dict(mono_ns=37*s.MS)):
            with self.assertRaises(ValueError):
                s.inspect(path, trial, dict(samples=[samples[0], dict(samples[-1], **change)]))
        with self.assertRaises(ValueError):
            s.inspect(path, trial, dict(samples=samples[:-1]))

    def test_reject_wrong_affinity(self):
        pids = dict(detail=22, stock=23)
        expected = [0, 1, 2, 3]
        record = dict(pids=dict(driver=6, observer=7, **pids),
                      masks=[dict(driver=expected, observer=[4], detail=expected, stock=expected)]*4)
        s.check_affinity(record, pids, [4])
        for bad in (dict(record, masks=record["masks"][1:]),
                    dict(record, pids=dict(record["pids"], observer=22)),
                    dict(record, pids=dict(record["pids"], detail=99))):
            with self.assertRaises(ValueError):
                s.check_affinity(bad, pids, [4])
        with self.assertRaises(ValueError):
            s.check_affinity(record, pids, expected)


if __name__ == "__main__":
    unittest.main()
