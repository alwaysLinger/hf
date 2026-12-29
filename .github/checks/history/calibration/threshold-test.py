"""Offline counterexamples for M53 latency and coverage gates."""
from pathlib import Path
import runpy
import unittest

gate = runpy.run_path(str(Path(__file__).with_name("m53-check.py")))
MS = gate["MS"]
evaluate = gate["evaluate"]


def calibration():
    trials, controls = [], {}
    for i, profile in enumerate("ABCBCACAB"):
        trials.append(dict(load="sync", name=f"k{i}", profile=profile,
                           sync=dict(lost=0, slots=2560), observed=dict(errors=0, dropped=0),
                           resources={"stock": dict(growth=0, bounded=True)}, stalls=[]))
        if profile == "C":
            trials[-1]["observer"] = dict(max_clock_ns=MS)
        rows = [dict(id=f"c{500+i}-stock-{j}", job_us=100_000,
                     parts={"finish": 20*MS}) for j in range(1408)]
        controls.setdefault((profile, "stock"), []).append({"rows": rows})
        if i == 4:
            for row in rows[:5]:
                row["parts"]["finish"] += 1
                trials[-1]["stalls"].append(dict(arm="stock", id=row["id"], finish_ns=20*MS+1,
                                                 interval=(1, 20*MS+2), quality="valid",
                                                 frames=dict(n=1, owned=1, tx=0, rx=0)))
    return trials, controls


class Thresholds(unittest.TestCase):
    def test_strict_both(self):
        compare = gate["compare"]
        for base, delta, exceeded in [(50_000, 10_000, False), (110_000, 11_000, False),
                                      (50_000, 10_001, True), (110_000, 11_001, True),
                                      (50_000, -30_000, False)]:
            self.assertEqual(compare(base, base+delta), dict(delta=delta, exceeded=exceeded))

    def test_pooled_nearest_rank(self):
        self.assertEqual(gate["p99"](range(1, 101)), 99)
        self.assertEqual(gate["p99"](range(1, 102)), 100)
        trials, controls = calibration()
        for row in controls["B", "stock"][0]["rows"][:43]:
            row["job_us"] += 20_000
        self.assertEqual(evaluate(trials, controls, "stock")["blocked"], ["p99"])
        controls["B", "stock"][0]["rows"][0]["job_us"] = 100_000
        self.assertFalse(evaluate(trials, controls, "stock")["blocked"])

    def test_uncertainty_stays_in_denominator(self):
        trials, controls = calibration()
        def result():
            return evaluate(trials, controls, "stock")["coverage"]
        self.assertEqual(result()["valid"], 5)
        calls = trials[4]["stalls"]
        calls[0]["quality"] = "no_frame"
        calls[0].pop("frames")
        self.assertEqual((result()["n"], result()["valid"], result()["target"]), (5, 4, True))
        calls[1]["interval"] = (1, 21*MS+2)
        self.assertEqual((result()["n"], result()["clock"], result()["target"]), (5, 1, False))
        trials[4]["observer"]["max_clock_ns"] += 1
        self.assertEqual((result()["clock"], result()["valid"]), (5, 0))
        for row in controls["C", "stock"][1]["rows"]:
            row["parts"]["finish"] = 20*MS
        calls.clear()
        self.assertIsNone(result()["target"])
        self.assertEqual(evaluate(trials, controls, "stock")["blocked"], ["no_slow_calls"])

    def test_moved_id_and_reversed_call(self):
        trials, controls = calibration()
        calls = trials[4]["stalls"]
        trials[4]["observer"]["max_clock_ns"] += 1
        trials[6]["stalls"].append(calls.pop())
        with self.assertRaisesRegex(ValueError, "wrong trial"):
            evaluate(trials, controls, "stock")
        calls.append(trials[6]["stalls"].pop())
        calls[-1]["interval"] = (100, 10)
        with self.assertRaisesRegex(ValueError, "reversed call"):
            evaluate(trials, controls, "stock")

    def test_ambiguous_binding_and_empty_queue(self):
        trials, controls = calibration()
        calls = trials[4]["stalls"]
        calls[0]["quality"] = "ambiguous"
        calls[0].pop("frames")
        calls[1]["frames"].update(owned=0, tx=None, rx=None)
        c = evaluate(trials, controls, "stock")["coverage"]
        self.assertEqual((c["n"], c["valid"], c["ambiguous"], c["owned"], c["tx"], c["rx"]),
                         (5, 4, 1, 3, 0, 0))
        calls[2]["frames"]["n"] = 0
        with self.assertRaisesRegex(ValueError, "invalid frame counts"):
            evaluate(trials, controls, "stock")

    def test_sync_and_resources_are_per_trial(self):
        trials, controls = calibration()
        trials[0]["sync"]["lost"] = 25
        trials[4]["resources"]["stock"]["growth"] = 1023
        self.assertFalse(evaluate(trials, controls, "stock")["blocked"])
        trials[0]["sync"]["lost"] = 26
        trials[4]["resources"]["stock"]["growth"] = 1024
        trials[8]["observed"].update(errors=1, dropped=1)
        self.assertEqual(evaluate(trials, controls, "stock")["blocked"],
                         ["sync", "resources", "errors", "dropped"])

    def test_reject_missing_reordered_or_duplicate_records(self):
        trials, controls = calibration()
        with self.assertRaises(ValueError):
            evaluate(trials[::-1], controls, "stock")
        with self.assertRaises(ValueError):
            evaluate(trials[:-1], controls, "stock")
        calls = trials[4]["stalls"]
        calls.pop()
        with self.assertRaises(ValueError):
            evaluate(trials, controls, "stock")
        calls.append(calls[0])
        with self.assertRaises(ValueError):
            evaluate(trials, controls, "stock")
        calls.pop()
        controls["C", "stock"][1]["rows"][4]["parts"]["finish"] = 20*MS
        trials[4].pop("observer")
        with self.assertRaises(ValueError):
            evaluate(trials, controls, "stock")


if __name__ == "__main__":
    unittest.main()
