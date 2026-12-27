"""Scheduler extraction witnesses, including counters that overlap another goroutine."""
import csv
from pathlib import Path
import runpy
import tempfile
import unittest

m44 = runpy.run_path(str(Path(__file__).with_name("m44-schedule.py")))
# GoID names the goroutine changing state, even for a wakeup by a different G.
# A new trace generation may repeat the current state without the old reason.
SAMPLE = b"""M=1 P=0 G=5 Log Time=10 Task=0 Category="m44.start" Message="id-1"
M=1 P=0 G=5 StateTransition Time=11 GoID=5 Running->Waiting Reason="chan receive"
M=1 P=0 G=6 Log Time=15 Task=0 Category="m44.enter" Message="id-1"
M=1 P=0 G=6 StateTransition Time=20 GoID=6 Running->Waiting Reason="network"
M=1 P=0 G=8 StateTransition Time=21 GoID=6 Waiting->Waiting Reason=""
M=1 P=0 G=8 StateTransition Time=30 GoID=6 Waiting->Runnable Reason=""
M=1 P=0 G=8 StateTransition Time=32 GoID=6 Runnable->Runnable Reason=""
M=1 P=0 G=-1 StateTransition Time=40 GoID=6 Runnable->Running Reason=""
M=1 P=0 G=6 StateTransition Time=45 GoID=6 Running->Syscall Reason=""
M=1 P=0 G=6 StateTransition Time=47 GoID=6 Syscall->Runnable Reason=""
M=1 P=0 G=-1 StateTransition Time=50 GoID=6 Runnable->Running Reason=""
M=1 P=0 G=6 Log Time=55 Task=0 Category="m44.exit" Message="id-1"
M=1 P=0 G=6 StateTransition Time=57 GoID=5 Waiting->Runnable Reason=""
M=1 P=0 G=-1 StateTransition Time=60 GoID=5 Runnable->Running Reason=""
M=1 P=0 G=5 Log Time=62 Task=0 Category="m44.end" Message="id-1"
M=1 P=0 G=5 Log Time=65 Task=0 Category="m44.start" Message="id-2"
M=1 P=0 G=5 Log Time=75 Task=0 Category="m44.end" Message="id-2"
"""


class Schedule(unittest.TestCase):
    def setUp(self):
        tmp = tempfile.TemporaryDirectory()
        self.addCleanup(tmp.cleanup)
        self.folder = Path(tmp.name)

    def verify(self, events=SAMPLE, expected=None):
        rows = list(m44["extract"](events.splitlines()))
        with (self.folder/"schedule.csv").open("w", newline="") as f:
            writer = csv.writer(f)
            writer.writerow(m44["HEADER"])
            writer.writerows(rows)
        return m44["validate"](self.folder, expected or {"id-1": True, "id-2": False})

    def test_wakeup_and_snapshot(self):
        series = self.verify()
        self.assertEqual(series["id-1", "inbox"], dict(
            start_ns=5, duration_ns=40, running_ns=15, runnable_ns=13, network_ns=10,
            waiting_ns=0, syscall_ns=2, max_runnable_ns=10, runnable_count=2,
            timeline=[(15, 25), (32, 35)]))
        job = series["id-1", "job"]
        self.assertEqual((job["start_ns"], job["waiting_ns"], job["timeline"]), (0, 46, [(47, 50)]))
        self.assertEqual(series["id-2", "job"]["running_ns"], 10)

    def test_bad_markers_and_missing_transitions(self):
        for wrong in (SAMPLE.split(b"Time=75")[0], SAMPLE.replace(b"m44.enter", b"m44.start"),
                      SAMPLE.replace(b"id-2", b"id-1"), SAMPLE.replace(b"GoID=6 Running->Waiting", b"GoID=7 Running->Waiting"),
                      SAMPLE.replace(b"Time=20", b"Time=14"), SAMPLE.replace(b"m44.end", b"m44.exit")):
            with self.assertRaises(ValueError):
                self.verify(wrong)

    def test_wire_clock_and_generation_scoped_strings(self):
        def generation(n, label, stamp):
            return f"""EventBatch gen={n} m=0 time=1 size=22
Sync
Frequency freq=15625000
EventBatch gen={n} m=2 time={stamp} size=15
GoStart dt=5 g=3 g_seq=7
UserLog dt=3 task=0 key_string=1 value_string=2 stack=1
EventBatch gen={n} m=0 time=0 size=52
Strings
String id=1
    data="m44.{label}"
String id=2
    data="id-0"
EndOfGeneration
""".encode()

        raw = generation(1, "start", 100)+generation(2, "end", 200)

        def markers(values):
            return m44["wire_markers"](iter(values.splitlines()))

        self.assertEqual(markers(raw), {("id-0", "start"): 108*64, ("id-0", "end"): 208*64})
        for bad in (raw.replace(b"15625000", b"123"), raw[:-10], raw.replace(b"m44.end", b"m44.start")):
            with self.assertRaises(ValueError):
                markers(bad)

    def test_bad_record(self):
        for expected in ({"id-1": False, "id-2": False}, {"id-1": True, "id-2": True}, {"id-1": True}):
            with self.assertRaises(ValueError):
                self.verify(expected=expected)
        for field in ("start_ns", "duration_ns", "runnable_count", "max_runnable_ns", "timeline"):
            self.verify()
            path = self.folder/"schedule.csv"
            with path.open(newline="") as f:
                rows = list(csv.reader(f))
            rows[1][m44["HEADER"].index(field)] = "99"
            with path.open("w", newline="") as f:
                csv.writer(f).writerows(rows)
            with self.assertRaises(ValueError):
                m44["validate"](self.folder, {"id-1": True, "id-2": False})


if __name__ == "__main__":
    unittest.main()
