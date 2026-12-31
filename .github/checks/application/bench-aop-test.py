"""Exercise the allocation gate without compiling Go or timing a benchmark."""

import runpy
import unittest
from pathlib import Path

check = runpy.run_path(str(Path(__file__).with_name("bench-aop.py")))["check_samples"]
SAMPLE = "BenchmarkAOP/Func-4  1234  1.25 ns/op  0 B/op  0 allocs/op\n"


def row(name, alloc_b=0, alloc_n=0):
    return f"Benchmark{name}-4  1234  1.25 ns/op  {alloc_b} B/op  {alloc_n} allocs/op\n"


class AllocationGate(unittest.TestCase):
    def test_require_every_sample(self):
        check(SAMPLE * 2, {"AOP/Func"}, 2, True)
        for output in ("", "--- SKIP: BenchmarkAOP/Func", SAMPLE, SAMPLE * 3,
                       SAMPLE * 2 + SAMPLE.replace("Func", "Unknown"),
                       SAMPLE + SAMPLE.replace("1234", "0"),
                       SAMPLE + SAMPLE.replace("ns/op", "ms/op")):
            with self.subTest(output=output), self.assertRaises(SystemExit):
                check(output, {"AOP/Func"}, 2, True)

    def test_check_each_measurement(self):
        for unit in ("B/op", "allocs/op"):
            extra = SAMPLE.replace("0 " + unit, "1 " + unit)
            with self.subTest(unit=unit), self.assertRaises(SystemExit):
                check(SAMPLE + extra + SAMPLE, {"AOP/Func"}, 3, True)

    def test_paired_comparisons(self):
        # Identical increase on both Direct and Woven (e.g. stdlib change across Go versions) passes.
        pair = {"Business/Reader/Direct", "Business/Reader/Woven"}
        check(row("Business/Reader/Direct", 40, 3) + row("Business/Reader/Woven", 40, 3), pair, 1, True)

        # Equal allocations on ReceiverBoxing pass; woven-only increase fails.
        box = {"ReceiverBoxing/Direct", "ReceiverBoxing/Woven"}
        check(row("ReceiverBoxing/Direct", 24, 1) + row("ReceiverBoxing/Woven", 24, 1), box, 1, True)
        with self.assertRaises(SystemExit):
            check(row("ReceiverBoxing/Direct", 24, 1) + row("ReceiverBoxing/Woven", 48, 2), box, 1, True)

        # Woven-only regression on UserCallback / Copy / Reader must fail.
        for name, db, da, wb, wa in (
            ("Business/UserCallback", 0, 0, 64, 4),
            ("Business/UserCallback", 0, 0, 16, 0),
            ("Business/Copy", 16, 1, 32, 2),
            ("Business/Reader", 33, 2, 49, 2),
        ):
            expected = {f"{name}/Direct", f"{name}/Woven"}
            out = row(f"{name}/Direct", db, da) + row(f"{name}/Woven", wb, wa)
            with self.subTest(name=name, wb=wb, wa=wa), self.assertRaises(SystemExit):
                check(out, expected, 1, True)

        # ResliceLiteral permits the known 16 B / 1 alloc delta, but rejects any further regression.
        reslice = {"Business/ResliceLiteral/Direct", "Business/ResliceLiteral/Woven"}
        check(row("Business/ResliceLiteral/Direct", 0, 0) + row("Business/ResliceLiteral/Woven", 16, 1), reslice, 1, True)
        with self.assertRaises(SystemExit):
            check(row("Business/ResliceLiteral/Direct", 0, 0) + row("Business/ResliceLiteral/Woven", 32, 2), reslice, 1, True)

        # Missing one side of a pair must fail when checking allocations.
        with self.assertRaises(SystemExit):
            check(row("Business/Copy/Woven", 16, 1), {"Business/Copy/Woven"}, 1, True)

        # Across multiple samples, a single woven spike fails via max(woven) - min(direct).
        multi_ok = (
            row("Business/UserCallback/Direct", 0, 0) * 3
            + row("Business/UserCallback/Woven", 0, 0) * 3
        )
        cb = {"Business/UserCallback/Direct", "Business/UserCallback/Woven"}
        check(multi_ok, cb, 3, True)
        multi_spike = (
            row("Business/UserCallback/Direct", 0, 0) * 3
            + row("Business/UserCallback/Woven", 0, 0) * 2
            + row("Business/UserCallback/Woven", 16, 1)
        )
        with self.assertRaises(SystemExit):
            check(multi_spike, cb, 3, True)

    def test_without_alloc_check_still_validates_samples(self):
        # Allocating regular and paired rows pass when check_allocs=False,
        # while missing samples or malformed output still fail.
        expected = {"AOP/Func", "Business/UserCallback/Direct", "Business/UserCallback/Woven"}
        out = (
            row("AOP/Func", 32, 2)
            + row("Business/UserCallback/Direct", 0, 0)
            + row("Business/UserCallback/Woven", 64, 4)
        )
        check(out, expected, 1, False)
        with self.assertRaises(SystemExit):
            check(row("AOP/Func", 32, 2), expected, 1, False)
        with self.assertRaises(SystemExit):
            check(SAMPLE.replace("ns/op", "ms/op"), {"AOP/Func"}, 1, False)


if __name__ == "__main__":
    unittest.main()
