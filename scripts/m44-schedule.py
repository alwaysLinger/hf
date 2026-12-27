"""Reduce a private Go execution trace to the two marked goroutines per M44 ID.

Times are trace-relative nanoseconds. Each goroutine partitions its own marked
interval. Job, inbox and application timings overlap and must not be summed.
"""
import argparse
import csv
import os
from pathlib import Path
import re
import subprocess
import tempfile

STATES = (b"Running", b"Runnable", b"Waiting", b"Syscall")
TOTALS = ["running_ns", "runnable_ns", "network_ns", "waiting_ns", "syscall_ns"]
FIELDS = ["start_ns", "duration_ns", *TOTALS, "max_runnable_ns", "runnable_count"]
HEADER = ["id", "role", *FIELDS, "timeline"]
MARKER = re.compile(rb'G=(\d+) Log Time=(\d+) Task=\d+ Category="m44\.(start|end|enter|exit)" Message="([\w.-]+)"$')


def check(ok, detail):
    if not ok:
        raise ValueError("M44 schedule: " + str(detail))


class Span:
    def __init__(self, key, start):
        self.key = key
        self.start = self.last = start
        self.state = b"Running"
        self.network = False
        self.total = dict.fromkeys((*STATES, b"Network"), 0)
        self.runs = []
        self.prev_end = start

    def step(self, now, old, new, reason):
        check(old == self.state and now > self.last and new in STATES, self.key)
        # Generation boundaries can repeat Waiting or Runnable with no
        # reason. Keep the original wait class and the unbroken interval.
        if old == new:
            return
        elapsed = now - self.last
        self.total[b"Network" if self.network else old] += elapsed
        if old == b"Runnable":
            self.runs.append((self.last-self.prev_end, elapsed))
            self.prev_end = now
        self.state, self.last = new, now
        self.network = new == b"Waiting" and reason == b'Reason="network"'

    def finish(self, now, zero):
        check(self.state == b"Running" and now > self.last, self.key)
        t = self.total
        t[b"Running"] += now - self.last
        # Each pair is the gap from the preceding end, then the length.
        # The first gap starts at this role's opening marker.
        timeline = " ".join(f"{gap}+{length}" for gap, length in self.runs)
        return [*self.key, self.start-zero, now-self.start, t[b"Running"], t[b"Runnable"],
                t[b"Network"], t[b"Waiting"], t[b"Syscall"],
                max((n for _, n in self.runs), default=0), len(self.runs), timeline]


def extract(lines):
    """Read Go 1.26–1.28rc1 parsed events, discarding stacks and unrelated events."""
    active, seen, jobs = {}, set(), set()
    zero = previous = None
    transitions = 0
    for line in lines:
        if not line.startswith(b"M="):
            continue
        if b" StateTransition " in line and b" GoID=" in line:
            # The emitting G may be the waker. GoID is the state owner.
            fields = line.rstrip().split(b" ", 7)
            check(len(fields) == 8 and fields[5].startswith(b"GoID="), "unrecognized transition")
            _, _, _, _, stamp, owner, change, reason = fields
            span = active.get(owner[5:])
            if span is not None:
                check(stamp.startswith(b"Time=") and reason.startswith(b'Reason="'), span.key)
                old, new = change.split(b"->")
                span.step(int(stamp[5:]), old, new, reason)
                transitions += 1
        elif b' Category="m44.' in line:
            match = MARKER.search(line)
            check(match, "unrecognized marker")
            gid, stamp, mark, label = match.groups()
            now, mid = int(stamp), label.decode("ascii")
            check(previous is None or now > previous, mid)
            previous = now
            role = "job" if mark in (b"start", b"end") else "inbox"
            key = mid, role
            if mark in (b"start", b"enter"):
                check(gid not in active and key not in seen, key)
                if role == "job":
                    jobs.add(mid)
                    if zero is None:
                        zero = now
                else:
                    check(mid in jobs, key)
                active[gid] = Span(key, now)
                seen.add(key)
            else:
                span = active.pop(gid, None)
                check(span and span.key == key and mid in jobs, key)
                if role == "job":
                    check(all(s.key[0] != mid for s in active.values()), key)
                    jobs.remove(mid)
                yield span.finish(now, zero)
    check(zero is not None and not active and not jobs and transitions, "empty or incomplete trace")


def validate(folder, expected):
    """Validate the archive against {message_id: succeeded}. No live toolchain needed."""
    result = {}
    end = 0
    with (Path(folder)/"schedule.csv").open(newline="") as f:
        rows = csv.reader(f, strict=True)
        check(next(rows, None) == HEADER, "columns")
        for row in rows:
            check(len(row) == len(HEADER), "column count")
            mid, role, *numbers, encoded = row
            key = mid, role
            check(mid in expected and key not in result and
                  (role == "job" or (role == "inbox" and expected[mid])), key)
            data = result[key] = dict(zip(FIELDS, map(int, numbers), strict=True))
            start, duration = data["start_ns"], data["duration_ns"]
            check(min(data.values()) >= 0 and data["running_ns"] > 0 and
                  sum(data[k] for k in TOTALS) == duration, key)
            # Written in closing marker order. A callback is joined before
            # the job handler returns, even when the lease has been lost.
            check(start+duration > end, key)
            end = start+duration
            if role == "job" and expected[mid]:
                child = result.get((mid, "inbox"))
                check(child and child["start_ns"] > start and
                      child["start_ns"]+child["duration_ns"] < end, key)
            intervals = []
            offset = 0
            for pair in encoded.split():
                gap, length = map(int, pair.split("+"))
                left = offset + gap
                offset = left + length
                check(gap > 0 and length > 0 and offset < duration, key)
                intervals.append((left, offset))
            check(len(intervals) == data["runnable_count"] and
                  sum(b-a for a, b in intervals) == data["runnable_ns"] and
                  max((b-a for a, b in intervals), default=0) == data["max_runnable_ns"], key)
            data["timeline"] = intervals
    check(result and len(result) == len(expected)+sum(expected.values()) and
          min(r["start_ns"] for r in result.values()) == 0, "missing records or origin")
    return result


WIRE = ["id", "role", "raw_start_ns", "raw_end_ns", "start_shift_ns", "end_shift_ns"]


def wire_markers(lines):
    """Recover UserLog times before the trace reader imposes causal ordering."""
    times, strings, pending = {}, {}, []
    generation, frequency = None, None
    for line in lines:
        if line.startswith(b"EventBatch "):
            parts = line.split()
            current = int(parts[1].split(b"=")[1])
            check(generation in (None, current), "interleaved trace generations")
            generation = current
            ticks = int(parts[3].split(b"=")[1])
        elif line.startswith(b"Frequency "):
            frequency = int(line.split(b"=")[1])
        elif line.startswith(b"String "):
            index = int(line.split(b"=")[1])
            value = next(lines, b"").strip()
            check(value.startswith(b'data="') and value.endswith(b'"'), "wire string")
            strings[index] = value[6:-1]
        elif line.startswith(b"EndOfGeneration"):
            check(generation is not None and frequency == 15_625_000, "trace clock")
            for key, label, when in pending:
                name = strings[key]
                if not name.startswith(b"m44."):
                    continue
                marker = (strings[label].decode("ascii"), name[4:].decode("ascii"))
                check(marker not in times, "repeated wire marker")
                times[marker] = when*64
            generation, frequency = None, None
            strings.clear()
            pending.clear()
        elif b" dt=" in line:
            # Deltas are relative to the previous timed event in this batch,
            # including events from goroutines unrelated to the workload.
            ticks += int(line.split(b" dt=", 1)[1].split(b" ", 1)[0])
            if line.startswith(b"UserLog "):
                fields = line.split()
                pending.append((int(fields[3].split(b"=")[1]), int(fields[4].split(b"=")[1]), ticks))
    check(times and generation is None, "incomplete wire trace")
    return times


def record_markers(trace, folder):
    with subprocess.Popen(["go", "tool", "trace", "-d=wire", str(trace.resolve())],
                          stdout=subprocess.PIPE, bufsize=1 << 20) as proc:
        times = wire_markers(proc.stdout)
        check(proc.wait() == 0, "wire extraction")
    zero = min(times.values())
    target = folder/"markers.csv"
    with (folder/"schedule.csv").open(newline="") as source, tempfile.NamedTemporaryFile(
            "w", dir=folder, newline="") as f:
        writer = csv.writer(f, lineterminator="\n")
        writer.writerow(WIRE)
        for row in csv.DictReader(source):
            mid, role = row["id"], row["role"]
            left, right = ("start", "end") if role == "job" else ("enter", "exit")
            a, b = (times.pop((mid, k))-zero for k in (left, right))
            start = int(row["start_ns"])
            writer.writerow([mid, role, a, b, start-a, start+int(row["duration_ns"])-b])
        check(not times, "unpaired wire markers")
        f.flush()
        os.link(f.name, target)


def validate_markers(folder, spans):
    """Join original and parsed endpoints, retaining every reader correction."""
    with (folder/"markers.csv").open(newline="") as f:
        rows = csv.reader(f, strict=True)
        check(next(rows, []) == WIRE, "marker columns")
        for key, span in spans.items():
            row = next(rows, [])
            check(len(row) == len(WIRE) and tuple(row[:2]) == key, "marker order")
            a, b, da, db = map(int, row[2:])
            start = span["start_ns"]
            check(0 <= a < b and a % 64 == b % 64 == 0 and
                  a+da == start and b+db == start+span["duration_ns"], "marker times "+key[0])
            span.update(raw_start=a, raw_end=b, shift=max(abs(da), abs(db)))
            if key[1] == "job" and (child := spans.get((key[0], "inbox"))):
                check(a < child["raw_start"] < child["raw_end"] < b, "wire nesting "+key[0])
        check(next(rows, None) is None and min(s["raw_start"] for s in spans.values()) == 0, "marker origin")


def record(trace, folder):
    # Parsing emits many stack frames per event. Never store the debug dump
    # or the original trace alongside the metrics. Publish only on success.
    command = ["go", "tool", "trace", "-d=parsed", str(trace.resolve())]
    target = folder/"schedule.csv"
    check(not target.exists(), "schedule.csv exists")
    with tempfile.NamedTemporaryFile("w", dir=folder, newline="") as f:
        writer = csv.writer(f, lineterminator="\n")
        writer.writerow(HEADER)
        count = 0
        with subprocess.Popen(command, stdout=subprocess.PIPE, bufsize=1 << 20) as proc:
            for row in extract(proc.stdout):
                writer.writerow(row)
                count += 1
            if proc.wait():
                raise subprocess.CalledProcessError(proc.returncode, command)
        f.flush()
        os.link(f.name, target)
    record_markers(trace, folder)
    print("M44 schedule:", count, "marked intervals")


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("trace", type=Path)
    parser.add_argument("folder", type=Path)
    args = parser.parse_args()
    record(args.trace, args.folder)
