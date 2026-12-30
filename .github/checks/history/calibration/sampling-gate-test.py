"""Small decision counterexamples, with no load generator or application."""
import unittest

import sampling_gate as gate


def calls(n=0, valid=0, batches=0, trials=0):
    return dict(calls=16896, n=n, valid=valid, no_frame=n-valid, clock=0, owned=0, tx=0, rx=0,
                batches_with_slow=batches, trials_with_slow=trials, target=5*valid >= 4*n if n else None)


def panel(**kw):
    return {k: calls(**kw) for k in gate.KEYS}


class Panels(unittest.TestCase):
    def test_zero_never_passes(self):
        p = panel(n=2, valid=2, batches=2, trials=2)
        p["sync/stock"] = calls()
        result = gate.assess([p]*gate.MAX_PANELS)
        self.assertEqual(result["decision"], "blocked")
        self.assertIsNone(result["groups"]["sync/stock"]["target"])
        self.assertEqual(result["blocked"], ["sync/stock"])

    def test_exact_threshold_and_strict_misses(self):
        for valid in (4, 3):
            p = panel(n=5, valid=valid, batches=2, trials=2)
            self.assertEqual(gate.assess([p])["decision"], "continue")
            result = gate.assess([p, p])
            self.assertEqual(result["decision"], "pass" if valid == 4 else "blocked")
            with self.assertRaises(ValueError):
                gate.assess([p, p, p])

    def test_stop_depends_on_incidence_only(self):
        for valid in (0, 5):
            p = panel(n=5, valid=valid, batches=1, trials=1)
            data = [panel(), p]
            self.assertEqual(gate.assess(data)["decision"], "continue")
            self.assertNotEqual(gate.assess(data+[p])["decision"], "continue")

    def test_pool_ids_not_ratios(self):
        p = panel(n=1, valid=0, batches=1, trials=1)
        q = panel(n=9, valid=9, batches=1, trials=1)
        self.assertEqual(gate.assess([p, q])["decision"], "pass")
        self.assertEqual(gate.assess([p]*2)["decision"], "blocked")

    def test_malformed_inputs(self):
        for key, value in (("valid", 1), ("target", True), ("calls", 16895), ("trials_with_slow", 1)):
            p = panel()
            p["quiet/detail"][key] = value
            with self.assertRaises(ValueError, msg=key):
                gate.assess([p])
        with self.assertRaises(ValueError):
            gate.assess([panel()]*(gate.MAX_PANELS+1))


if __name__ == "__main__":
    unittest.main()
