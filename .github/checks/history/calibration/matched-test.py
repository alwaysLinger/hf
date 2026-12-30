"""Check the paired key schedule on the restored inputs, without launching a workload."""
from collections import Counter
import unittest

import m53_session as study

old = study.replay.old
driver = study.previous["old"]["Continuous"]
ordering = old["prior"]["ordering"]


def positions(order):
    return order.index(("stock", 0))


class Matched(unittest.TestCase):
    def test_every_profile_sees_the_same_gap_distribution(self):
        # The synthetic key repeats once, on consecutive ticks. At two
        # batches/s its inter-arrival gap is two half-seconds plus Δposition.
        for go in study.STABLE:
            reverse = int(go == "go1.27.0")
            for sequence in (study.order(False), study.diagnostic_order()):
                strata = {}
                for mode, name in sequence:
                    trial = object.__new__(driver)
                    trial.number = old["layout"](go, name, False)[2][0][0]
                    times = []
                    for tick in range(48):
                        # The common HTTP driver maps its two historical arm names by position.
                        mapping = dict(zip(study.driver["paired"]["ARMS"], trial.names, strict=True))
                        emitted = [(mapping[a], cap) for a, cap in trial.pair(tick, reverse)]
                        self.assertEqual(emitted, ordering(go, trial.number, tick))
                        self.assertEqual(set(emitted), {("stock", 0), ("detail", 0)})
                        times.append(positions(emitted))
                    self.assertEqual(times, strata.setdefault(mode, times))
                    for length in (16, 48):
                        self.assertEqual(Counter(2+times[i+1]-times[i] for i in range(0, length, 2)),
                                         {1: length//4, 3: length//4})

    def test_unmatched_order_rejected(self):
        for go in study.STABLE:
            for cycle in (500, 501, 502):
                for tick in (0, 1, 2, 3):
                    first = (cycle+tick+(go == "go1.27.0")) % 2
                    if (tick//2) % 2 != cycle % 2:
                        self.assertNotEqual(ordering(go, cycle, tick)[0][0], old["ARMS"][first])


if __name__ == "__main__":
    unittest.main()
